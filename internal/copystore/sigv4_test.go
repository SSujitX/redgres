package copystore

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

// The examples that AWS gives for its own S3, with the signatures it says come out:
// https://docs.aws.amazon.com/AmazonS3/latest/API/sig-v4-header-based-auth.html
func TestSignaturesAreThoseOfAWS(t *testing.T) {
	t.Parallel()
	s := signer{"AKIAIOSFODNN7EXAMPLE", "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY", "us-east-1"}
	at := time.Date(2013, 5, 24, 0, 0, 0, 0, time.UTC)
	const host = "examplebucket.s3.amazonaws.com"
	for name, test := range map[string]struct {
		method string
		url    *url.URL
		header map[string]string
		sum    string
		want   string
	}{
		"get a part of a file": {"GET", address(host, "/test.txt", nil), map[string]string{"Range": "bytes=0-9"}, emptySum,
			"SignedHeaders=host;range;x-amz-content-sha256;x-amz-date,Signature=f0e8bdb87c964420e857bd35b5d6ed310bd44f0170aba48dd91039c6036bdb41"},
		"put a file with a sign in its name": {"PUT", address(host, "/test$file.text", nil),
			map[string]string{"Date": "Fri, 24 May 2013 00:00:00 GMT", "X-Amz-Storage-Class": "REDUCED_REDUNDANCY"}, "44ce7dd67c959e0d3524ffac1771dfbba87d2b6b4b4e99e42034a8b803f8b072",
			"SignedHeaders=date;host;x-amz-content-sha256;x-amz-date;x-amz-storage-class,Signature=98ad721746da40c64f1a55b78f14c238d841ea1380cd77a1b5971af0ece108bd"},
		"a question without a value": {"GET", address(host, "/", map[string]string{"lifecycle": ""}), nil, emptySum,
			"SignedHeaders=host;x-amz-content-sha256;x-amz-date,Signature=fea454ca298b7da1c68078a5d1bdbfbbe0d65c699e0f91ac7a200a0136783543"},
		"a list": {"GET", address(host, "/", map[string]string{"prefix": "J", "max-keys": "2"}), nil, emptySum,
			"SignedHeaders=host;x-amz-content-sha256;x-amz-date,Signature=34b48302e7b5fa45bde8084f4b7868a86f0a534bc59db6670ed5711ef69dc6f7"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			request := &http.Request{Method: test.method, URL: test.url, Header: http.Header{}}
			for name, value := range test.header {
				request.Header.Set(name, value)
			}
			s.sign(request, test.sum, at)
			want := "AWS4-HMAC-SHA256 Credential=AKIAIOSFODNN7EXAMPLE/20130524/us-east-1/s3/aws4_request," + test.want
			if got := request.Header.Get("Authorization"); got != want {
				t.Fatalf("got  %s\nwant %s", got, want)
			}
		})
	}
}

// What was signed is what the storage sees: no sign is written in another way by the
// library that sends it.
func TestAddressesGoOutAsTheyWereSigned(t *testing.T) {
	t.Parallel()
	u := address("s3.example.com:9000", "/bucket/a b+c=d@e/ü(1).age", map[string]string{"prefix": "a b/+", "uploads": ""})
	const want = "https://s3.example.com:9000/bucket/a%20b%2Bc%3Dd%40e/%C3%BC%281%29.age?prefix=a%20b%2F%2B&uploads="
	if u.String() != want {
		t.Fatalf("got  %s\nwant %s", u, want)
	}
	if again, err := url.Parse(want); err != nil || again.Path != u.Path || !strings.HasSuffix(u.EscapedPath(), "%281%29.age") {
		t.Fatalf("%v, %q", err, u.EscapedPath())
	}
}
