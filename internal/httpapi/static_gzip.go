package httpapi

import (
	"bytes"
	"compress/gzip"
	"io"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"
	"sync"
)

// The files of the page go out compressed, because on the setup address and through SSH
// nothing on the way does it. Only these files, never an answer of the API: that can hold a
// secret beside text that somebody else chose, and then its compressed size gives the secret
// away piece by piece (the BREACH attack).

// getsSmaller leaves out pictures and fonts, which are compressed already.
func getsSmaller(name string) bool {
	switch path.Ext(name) {
	case ".css", ".html", ".js", ".json", ".svg", ".txt", ".webmanifest":
		return true
	}
	return false
}

// packedFiles keeps the embedded files compressed, about 0.5 MB in all. Each is compressed
// once, at the first request for it and not at the start: the start stays as quick as it was,
// and beside the time on the line that one wait is short.
type packedFiles struct {
	mu    sync.Mutex
	files map[string]*packedFile
}

type packedFile struct {
	once        sync.Once
	contentType string
	data        []byte // nil when it did not get smaller
}

// get is only for files that exist, so the map cannot grow beyond them.
func (p *packedFiles) get(name string, file io.Reader) *packedFile {
	p.mu.Lock()
	packed := p.files[name]
	if packed == nil {
		if p.files == nil {
			p.files = map[string]*packedFile{}
		}
		packed = &packedFile{}
		p.files[name] = packed
	}
	p.mu.Unlock()
	// Outside the lock: whoever wants another file does not wait for this one.
	packed.once.Do(func() { packed.pack(name, file) })
	return packed
}

func (f *packedFile) pack(name string, file io.Reader) {
	plain, err := io.ReadAll(file)
	if err != nil {
		return
	}
	var out bytes.Buffer
	zip, err := gzip.NewWriterLevel(&out, gzip.BestCompression)
	if err != nil {
		return
	}
	if _, err := zip.Write(plain); err != nil || zip.Close() != nil || out.Len() >= len(plain) {
		return
	}
	// The type that http.ServeContent gives the plain file.
	if f.contentType = mime.TypeByExtension(path.Ext(name)); f.contentType == "" {
		f.contentType = http.DetectContentType(plain)
	}
	f.data = bytes.Clone(out.Bytes()) // without the spare room of the buffer
}

func (f *packedFile) write(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", f.contentType)
	w.Header().Set("Content-Encoding", "gzip")
	w.Header().Set("Content-Length", strconv.Itoa(len(f.data)))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(f.data)
	}
}

// wantsWholeFile is false for a range, which counts in the bytes of the plain file, and for a
// request with a condition. Browsers send neither here, and http.ServeContent knows both.
func wantsWholeFile(h http.Header) bool {
	for name := range h {
		if name == "Range" || strings.HasPrefix(name, "If-") {
			return false
		}
	}
	return true
}

// takesGzip reads Accept-Encoding (RFC 9110, 12.5.3). What it does not understand counts as a
// no, because everybody can read the plain file.
func takesGzip(h http.Header) bool {
	const unnamed = -1.0
	packed, plain, others := unnamed, unnamed, unnamed
	for _, item := range strings.Split(strings.Join(h.Values("Accept-Encoding"), ","), ",") {
		coding, params, _ := strings.Cut(item, ";")
		weight := codingWeight(params)
		switch strings.ToLower(strings.TrimSpace(coding)) {
		case "gzip", "x-gzip":
			packed = weight
		case "identity":
			plain = weight
		case "*":
			others = weight
		}
	}
	if packed == unnamed {
		packed = others
	}
	return packed > 0 && packed >= plain
}

func codingWeight(params string) float64 {
	if strings.TrimSpace(params) == "" {
		return 1
	}
	name, value, _ := strings.Cut(params, "=")
	weight, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
	if !strings.EqualFold(strings.TrimSpace(name), "q") || err != nil || !(weight >= 0 && weight <= 1) {
		return 0
	}
	return weight
}
