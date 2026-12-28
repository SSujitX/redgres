package copystore

import (
	"bytes"
	"context"
	"crypto/md5"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	// partBytes goes at once, and is what the memory holds of a file. S3 takes no part
	// under 5 MiB but the last one, and no more than 10,000 of them.
	partBytes = 16 << 20
	mostParts = 9_000
	// usualTries is how often one request is sent. With pauseBefore that is about a minute
	// without a connection.
	usualTries = 6
	// maxAnswer is what is read of an answer that is not a file. A list of 1000 names
	// has some hundred KiB.
	maxAnswer = 4 << 20
	// abortTime is for taking away the parts of an upload that failed. stopTime is the same,
	// also with SFTP, when the program is being stopped: systemd waits 30 seconds (TimeoutStopSec), and in
	// that time the end of the copy is written down, too.
	abortTime = time.Minute
	stopTime  = 5 * time.Second

	usualRegion = "us-east-1"
)

type s3Store struct {
	client *http.Client
	signer signer
	host   string
	// base begins the path of every request: the bucket, unless its name is in the host.
	base   string
	folder string // empty, or with a slash at its end
	Options
}

// newS3 connects to nothing yet. The bucket stands in the path, which every storage
// but AWS wants, or in the name of the host: for AWS, or when the owner typed it so.
func newS3(p Place, options Options) (*s3Store, error) {
	if p.Invalid() != "" {
		return nil, &Error{Code: StorageFailed, err: errors.New("this place cannot be one")}
	}
	host, port, err := splitAddress(p.Address, "443")
	if err != nil {
		return nil, &Error{Code: AddressUnknown, err: err}
	}
	region := p.Region
	if region == "" {
		region = regionOf(host)
	}
	s := &s3Store{signer: signer{p.KeyID, p.Secret, region}, host: p.Address, Options: options}
	if p.Folder != "" {
		s.folder = p.Folder + "/"
	}
	// The certificate of AWS does not hold for a bucket with a dot in its name.
	amazon := strings.HasSuffix(host, ".amazonaws.com") || strings.HasSuffix(host, ".amazonaws.com.cn")
	switch {
	case strings.HasPrefix(host, strings.ToLower(p.Bucket)+"."):
		s.base = "/"
	case amazon && !strings.Contains(p.Bucket, "."):
		s.base, s.host = "/", p.Bucket+"."+p.Address
	default:
		s.base = "/" + p.Bucket + "/"
	}
	if port == "443" {
		s.host = strings.TrimSuffix(s.host, ":443")
	}
	s.client = &http.Client{
		// Another address would get a request that was signed for this one.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		// HTTP/1.1 alone: over HTTP/2 the connection answers for the parts that wait, so
		// one that stands still is not noticed. No proxy from the environment either.
		Transport: &http.Transport{
			DialContext: s.dial, TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: options.roots},
			TLSHandshakeTimeout: 20 * time.Second,
			MaxIdleConnsPerHost: 1, IdleConnTimeout: time.Minute, DisableCompression: true,
			Protocols: onlyHTTP1(),
		},
	}
	return s, nil
}

func onlyHTTP1() *http.Protocols {
	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	return protocols
}

// regionOf finds the region in the addresses of the well known storages. What is wrong
// is found by the first request: the storage then names the right one.
func regionOf(host string) string {
	if strings.HasSuffix(host, ".r2.cloudflarestorage.com") {
		return "auto"
	}
	parts := strings.Split(host, ".")
	for i, part := range parts {
		if rest := parts[i+1:]; (part == "s3" || part == "dualstack") && len(rest) > 2 && regionText.MatchString(rest[0]) && strings.Contains(rest[0], "-") {
			return rest[0]
		}
	}
	if len(parts) > 2 && strings.HasSuffix(host, ".your-objectstorage.com") {
		return parts[len(parts)-3]
	}
	return usualRegion
}

func (s *s3Store) Close() error {
	s.client.CloseIdleConnections()
	return nil
}

// ask is one request that can be sent again.
type ask struct {
	method string
	name   string // of the file in the folder, or empty for the bucket
	query  map[string]string
	header map[string]string
	body   []byte
	// refused is the code when the storage does not let this key do it.
	refused string
}

// send tries until the storage has answered. The answer has to be closed when there is
// no error.
func (s *s3Store) send(ctx context.Context, a ask) (*http.Response, error) {
	var last error
	for try := range s.tries() {
		if try > 0 {
			if err := s.pause(ctx, try-1); err != nil {
				break
			}
		}
		response, err := s.once(ctx, a)
		if err == nil {
			return response, nil
		}
		last = err
		var known *Error
		if ctx.Err() != nil || errors.As(err, &known) && !known.Soon {
			break
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, errors.Join(err, last)
	}
	return nil, last
}

func (s *s3Store) once(ctx context.Context, a ask) (*http.Response, error) {
	path := s.base
	if a.name != "" {
		path += s.folder + a.name
	} else if path != "/" {
		path = strings.TrimSuffix(path, "/")
	}
	request := (&http.Request{Method: a.method, URL: address(s.host, path, a.query), Header: http.Header{}}).WithContext(ctx)
	sum := emptySum
	if len(a.body) > 0 {
		digest, old := sha256.Sum256(a.body), md5.Sum(a.body)
		sum = hex.EncodeToString(digest[:])
		// A bucket that locks its files asks for this one.
		request.Header.Set("Content-Md5", base64.StdEncoding.EncodeToString(old[:]))
		request.Body, request.ContentLength = io.NopCloser(bytes.NewReader(a.body)), int64(len(a.body))
	}
	for name, value := range a.header {
		request.Header.Set(name, value)
	}
	s.signer.sign(request, sum, s.now())
	request.Header.Set("User-Agent", "Redgres")
	if a.method == http.MethodPut && len(a.body) == 0 {
		request.Body = http.NoBody
	}
	response, err := s.client.Do(request)
	if err != nil {
		return nil, connectionError(err)
	}
	if response.StatusCode/100 == 2 {
		return response, nil
	}
	defer response.Body.Close()
	return nil, answerError(response, a.refused)
}

// answer reads what is no file.
func (s *s3Store) answer(ctx context.Context, a ask, into any) error {
	response, err := s.send(ctx, a)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(response.Body, maxAnswer+1))
	if err != nil {
		return connectionError(err)
	}
	if len(raw) > maxAnswer {
		return &Error{Code: NotAStorage, err: errors.New("the answer is too long")}
	}
	// A storage can say 200 before it knows, and then that it failed.
	var failed answerText
	if xml.Unmarshal(raw, &failed) == nil {
		return failed.meaning(response.StatusCode, response.Header, a.refused)
	}
	if into != nil && xml.Unmarshal(raw, into) != nil {
		return &Error{Code: NotAStorage, err: errors.New("the answer is not one of S3")}
	}
	return nil
}

// answerText is how S3 says no.
type answerText struct {
	XMLName xml.Name `xml:"Error"`
	Code    string   `xml:"Code"`
	Region  string   `xml:"Region"`
}

func answerError(response *http.Response, refused string) *Error {
	raw, _ := io.ReadAll(io.LimitReader(response.Body, 64<<10))
	var text answerText
	if err := xml.Unmarshal(raw, &text); err != nil {
		text = answerText{}
	}
	return text.meaning(response.StatusCode, response.Header, refused)
}

func (a answerText) meaning(status int, header http.Header, refused string) *Error {
	out := &Error{Code: StorageFailed, err: fmt.Errorf("status %d, %.60q", status, a.Code)}
	switch a.Code {
	case "RequestTimeTooSkewed":
		out.Code = ClockWrong
	case "InvalidAccessKeyId", "SignatureDoesNotMatch", "InvalidToken", "Unauthorized", "InvalidSecurity", "AccountProblem", "NotSignedUp":
		out.Code = KeyRefused
	case "NoSuchBucket", "InvalidBucketName":
		out.Code = BucketMissing
	case "NoSuchKey", "NoSuchUpload":
		out.Code = NotThere
	case "AuthorizationHeaderMalformed", "PermanentRedirect", "TemporaryRedirect", "IllegalLocationConstraintException", "InvalidRegion":
		out.Code = WrongRegion
		for _, region := range []string{a.Region, header.Get("X-Amz-Bucket-Region")} {
			if regionText.MatchString(region) {
				out.Detail = region
				break
			}
		}
	case "EntityTooLarge", "QuotaExceeded", "XMinioStorageFull", "InsufficientStorage", "ServiceQuotaExceededException", "TooManyBuckets":
		out.Code = NoRoom
	case "AccessDenied", "AllAccessDisabled", "MethodNotAllowed", "InvalidObjectState", "AccessForbidden":
		out.Code = refused
	case "RequestTimeout", "SlowDown", "InternalError", "ServiceUnavailable", "OperationAborted", "XAmzContentSHA256Mismatch", "BadDigest", "IncompleteBody":
		out.Soon = true
	case "":
		switch status {
		case http.StatusForbidden, http.StatusUnauthorized:
			out.Code = refused
		case http.StatusNotFound:
			out.Code = NotThere
		case http.StatusInsufficientStorage:
			out.Code = NoRoom
		case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther, http.StatusTemporaryRedirect, http.StatusPermanentRedirect, http.StatusMethodNotAllowed, http.StatusBadRequest:
			out.Code = NotAStorage
		}
	}
	if status >= 500 && status != http.StatusNotImplemented && out.Code == StorageFailed || status == http.StatusTooManyRequests || status == http.StatusRequestTimeout {
		out.Soon = true
	}
	return out
}

func (s *s3Store) Put(ctx context.Context, name string, size int64, from io.Reader) error {
	part := max(s.PartBytes, (size+mostParts-1)/mostParts)
	if size <= part {
		body := make([]byte, size)
		if err := readAll(from, body); err != nil {
			return err
		}
		return s.answer(ctx, ask{method: http.MethodPut, name: name, body: body, refused: WriteRefused}, nil)
	}
	return s.putParts(ctx, name, size, part, from)
}

// readAll fills part from what comes, and nothing may come after the last byte.
func readAll(from io.Reader, part []byte) error {
	if _, err := io.ReadFull(from, part); err != nil {
		return fmt.Errorf("what is sent ended too early: %w", err)
	}
	return nil
}

type finishedPart struct {
	Number int    `xml:"PartNumber"`
	ETag   string `xml:"ETag"`
}

func (s *s3Store) putParts(ctx context.Context, name string, size, part int64, from io.Reader) (err error) {
	var begun struct {
		XMLName  xml.Name `xml:"InitiateMultipartUploadResult"`
		UploadID string   `xml:"UploadId"`
	}
	begin := ask{method: http.MethodPost, name: name, query: map[string]string{"uploads": ""}, header: map[string]string{"Content-Type": "application/octet-stream"}, refused: WriteRefused}
	if err := s.answer(ctx, begin, &begun); err != nil {
		return err
	}
	if begun.UploadID == "" {
		return &Error{Code: NotAStorage, err: errors.New("the upload has no ID")}
	}
	defer func() {
		if err == nil {
			return
		}
		// The parts that are there would cost money without being seen. When this fails
		// too, Clean finds them the next time.
		limit := abortTime
		if ctx.Err() != nil {
			limit = stopTime
		}
		late, cancel := context.WithTimeout(context.WithoutCancel(ctx), limit)
		defer cancel()
		_ = s.abort(late, name, begun.UploadID)
	}()

	var done struct {
		XMLName xml.Name       `xml:"CompleteMultipartUpload"`
		Parts   []finishedPart `xml:"Part"`
	}
	buffer := make([]byte, part)
	for left, number := size, 1; left > 0; number++ {
		body := buffer[:min(part, left)]
		if err := readAll(from, body); err != nil {
			return err
		}
		tag, err := s.putPart(ctx, name, begun.UploadID, number, body)
		if err != nil {
			return err
		}
		done.Parts = append(done.Parts, finishedPart{number, tag})
		left -= int64(len(body))
	}
	list, err := xml.Marshal(done)
	if err != nil {
		return err
	}
	finish := ask{method: http.MethodPost, name: name, query: map[string]string{"uploadId": begun.UploadID}, header: map[string]string{"Content-Type": "application/xml"}, body: list, refused: WriteRefused}
	err = s.answer(ctx, finish, nil)
	if CodeOf(err) == NotThere {
		// The first answer was lost, and the upload is finished. The file says whether.
		if at, sizeErr := s.Size(ctx, name); sizeErr == nil && at == size {
			return nil
		}
	}
	return err
}

func (s *s3Store) putPart(ctx context.Context, name, upload string, number int, body []byte) (tag string, err error) {
	response, err := s.send(ctx, ask{method: http.MethodPut, name: name, query: map[string]string{"partNumber": strconv.Itoa(number), "uploadId": upload}, body: body, refused: WriteRefused})
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 64<<10)) // so that the connection is used again
	if tag = response.Header.Get("ETag"); tag == "" {
		return "", &Error{Code: NotAStorage, err: errors.New("the part has no tag")}
	}
	return tag, nil
}

func (s *s3Store) abort(ctx context.Context, name, upload string) error {
	return s.answer(ctx, ask{method: http.MethodDelete, name: name, query: map[string]string{"uploadId": upload}, refused: DeleteRefused}, nil)
}

func (s *s3Store) Size(ctx context.Context, name string) (int64, error) {
	response, err := s.send(ctx, ask{method: http.MethodHead, name: name, refused: ReadRefused})
	if err != nil {
		return 0, err
	}
	_ = response.Body.Close()
	return response.ContentLength, nil
}

func (s *s3Store) List(ctx context.Context, ours func(string) bool) (out []File, err error) {
	for next := ""; ; {
		query := map[string]string{"list-type": "2", "prefix": s.folder, "delimiter": "/"}
		if next != "" {
			query["continuation-token"] = next
		}
		var page struct {
			XMLName  xml.Name `xml:"ListBucketResult"`
			More     bool     `xml:"IsTruncated"`
			Next     string   `xml:"NextContinuationToken"`
			Contents []struct {
				Key  string    `xml:"Key"`
				Size int64     `xml:"Size"`
				At   time.Time `xml:"LastModified"`
			} `xml:"Contents"`
		}
		if err := s.answer(ctx, ask{method: http.MethodGet, query: query, refused: ListRefused}, &page); err != nil {
			return nil, err
		}
		for _, one := range page.Contents {
			if name := strings.TrimPrefix(one.Key, s.folder); one.Key == s.folder+name && ours(name) {
				out = append(out, File{name, one.Size, one.At})
			}
		}
		if !page.More || page.Next == "" || page.Next == next {
			return out, nil
		}
		next = page.Next
	}
}

func (s *s3Store) Open(ctx context.Context, name string, from int64) (io.ReadCloser, error) {
	a := ask{method: http.MethodGet, name: name, refused: ReadRefused}
	if from > 0 {
		a.header = map[string]string{"Range": "bytes=" + strconv.FormatInt(from, 10) + "-"}
	}
	response, err := s.send(ctx, a)
	if err != nil {
		return nil, err
	}
	if from > 0 && response.StatusCode != http.StatusPartialContent {
		_ = response.Body.Close()
		return nil, &Error{Code: NotAStorage, err: errors.New("it sends the file from its beginning")}
	}
	return response.Body, nil
}

func (s *s3Store) Delete(ctx context.Context, name string) error {
	err := s.answer(ctx, ask{method: http.MethodDelete, name: name, refused: DeleteRefused}, nil)
	if CodeOf(err) == NotThere {
		return nil
	}
	return err
}

func (s *s3Store) Clean(ctx context.Context, ours func(string) bool) error {
	var page struct {
		XMLName xml.Name `xml:"ListMultipartUploadsResult"`
		Uploads []struct {
			Key string `xml:"Key"`
			ID  string `xml:"UploadId"`
		} `xml:"Upload"`
	}
	// One page is enough: there is one for each copy that was cut off.
	if err := s.answer(ctx, ask{method: http.MethodGet, query: map[string]string{"uploads": "", "prefix": s.folder}, refused: ListRefused}, &page); err != nil {
		return err
	}
	var failed []error
	for _, one := range page.Uploads {
		if name := strings.TrimPrefix(one.Key, s.folder); one.Key == s.folder+name && ours(name) {
			failed = append(failed, s.abort(ctx, name, one.ID))
		}
	}
	return errors.Join(failed...)
}
