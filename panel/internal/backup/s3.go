package backup

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// s3Target is a bucket of an S3-compatible storage, addressed as
// <endpoint>/<bucket>/<prefix>/<name>, requests signed with AWS Signature 4.
type s3Target struct {
	r    Remote
	base *url.URL
	hc   *http.Client
	now  func() time.Time
	part int64
}

const s3PartSize = 64 << 20 // 10,000 parts: files up to 640 GB

func (r *Remote) cleanEndpoint() error {
	if r.Endpoint != "" && !strings.Contains(r.Endpoint, "://") {
		r.Endpoint = "https://" + r.Endpoint
	}
	r.Endpoint = strings.TrimRight(r.Endpoint, "/")
	u, err := url.Parse(r.Endpoint)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return errors.New("enter the storage's address without the bucket, for example https://s3.example.com")
	}
	if r.Bucket == "" || strings.ContainsAny(r.Bucket, "/? #") || r.AccessKey == "" {
		return errors.New("enter the bucket and the access key")
	}
	return nil
}

func newS3(r Remote) (*s3Target, error) {
	u, err := url.Parse(r.Endpoint)
	if err != nil {
		return nil, err
	}
	return &s3Target{r: r, base: u, now: time.Now, part: s3PartSize, hc: &http.Client{
		Transport: &http.Transport{
			Proxy: http.ProxyFromEnvironment, DialContext: (&net.Dialer{Timeout: 20 * time.Second}).DialContext,
			TLSHandshakeTimeout: 20 * time.Second, ResponseHeaderTimeout: 5 * time.Minute, ExpectContinueTimeout: 5 * time.Second,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }, // a signature is for one host
	}}, nil
}

func (t *s3Target) close() { t.hc.CloseIdleConnections() }

func (t *s3Target) key(name string) string {
	if t.r.Path == "" {
		return name
	}
	return t.r.Path + "/" + name
}

func (t *s3Target) put(ctx context.Context, name string, f io.ReaderAt, size int64) error {
	key := t.key(name)
	if size <= t.part {
		if _, _, err := t.do(ctx, "PUT", key, nil, io.NewSectionReader(f, 0, size)); err != nil {
			return err
		}
		return t.check(ctx, key, size)
	}
	_, body, err := t.do(ctx, "POST", key, url.Values{"uploads": {""}}, nil)
	if err != nil {
		return err
	}
	var up struct {
		UploadID string `xml:"UploadId"`
	}
	if err := xml.Unmarshal(body, &up); err != nil || up.UploadID == "" {
		return errors.New("the storage did not start the upload")
	}
	if err := t.parts(ctx, key, up.UploadID, f, size); err != nil {
		actx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second) // parts left behind cost money
		defer cancel()
		_, _, _ = t.do(actx, "DELETE", key, url.Values{"uploadId": {up.UploadID}}, nil)
		return err
	}
	return t.check(ctx, key, size)
}

func (t *s3Target) parts(ctx context.Context, key, id string, f io.ReaderAt, size int64) error {
	var done bytes.Buffer
	done.WriteString("<CompleteMultipartUpload>")
	n := 0
	for off := int64(0); off < size; off += t.part {
		n++
		q := url.Values{"partNumber": {strconv.Itoa(n)}, "uploadId": {id}}
		var h http.Header
		var err error
		for try := range 3 { // one part is cheap to send again
			if h, _, err = t.do(ctx, "PUT", key, q, io.NewSectionReader(f, off, min(t.part, size-off))); err == nil || ctx.Err() != nil {
				break
			}
			select {
			case <-ctx.Done():
			case <-time.After(time.Duration(try+1) * time.Second):
			}
		}
		if err != nil {
			return err
		}
		fmt.Fprintf(&done, "<Part><PartNumber>%d</PartNumber><ETag>", n)
		_ = xml.EscapeText(&done, []byte(h.Get("ETag")))
		done.WriteString("</ETag></Part>")
	}
	done.WriteString("</CompleteMultipartUpload>")
	_, body, err := t.do(ctx, "POST", key, url.Values{"uploadId": {id}}, io.NewSectionReader(bytes.NewReader(done.Bytes()), 0, int64(done.Len())))
	if err != nil {
		return err
	}
	if e := s3Error(body); e != "" { // this call can fail with status 200
		return errors.New(e)
	}
	return nil
}

func (t *s3Target) check(ctx context.Context, key string, size int64) error {
	h, _, err := t.do(ctx, "HEAD", key, nil, nil)
	if err != nil {
		return err
	}
	if got := h.Get("Content-Length"); got != strconv.FormatInt(size, 10) {
		return fmt.Errorf("%s of %d bytes arrived", got, size)
	}
	return nil
}

func (t *s3Target) remove(ctx context.Context, name string) error {
	_, _, err := t.do(ctx, "DELETE", t.key(name), nil, nil)
	if a := (*s3Answer)(nil); errors.As(err, &a) && a.status == 404 && (a.code == "" || a.code == "NoSuchKey") {
		return nil // gone already
	}
	return err
}

// do sends one signed request and returns the answer's header and (short) body.
func (t *s3Target) do(ctx context.Context, method, key string, q url.Values, body *io.SectionReader) (http.Header, []byte, error) {
	sum := sha256.New()
	var size int64
	if body != nil {
		size = body.Size()
		if _, err := io.Copy(sum, body); err != nil {
			return nil, nil, err
		}
		if _, err := body.Seek(0, io.SeekStart); err != nil {
			return nil, nil, err
		}
		// an answer within the time a slow line (about 1 Mbit/s) needs
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 5*time.Minute+time.Duration(size/(128<<10))*time.Second)
		defer cancel()
	}
	path := "/" + s3Escape(t.r.Bucket) + "/" + s3Escape(key)
	query := s3Query(q)
	u := *t.base
	u.Path, u.RawPath, u.RawQuery = "/"+t.r.Bucket+"/"+key, path, query
	var rd io.Reader
	if size > 0 {
		rd = body
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), rd)
	if err != nil {
		return nil, nil, err
	}
	req.ContentLength = size
	hash := hex.EncodeToString(sum.Sum(nil))
	at := t.now().UTC()
	stamp, day := at.Format("20060102T150405Z"), at.Format("20060102")
	req.Header.Set("X-Amz-Date", stamp)
	req.Header.Set("X-Amz-Content-Sha256", hash)
	scope := day + "/" + t.r.Region + "/s3/aws4_request"
	const signed = "host;x-amz-content-sha256;x-amz-date"
	canon := strings.Join([]string{method, path, query, "host:" + req.URL.Host, "x-amz-content-sha256:" + hash, "x-amz-date:" + stamp, "", signed, hash}, "\n")
	ch := sha256.Sum256([]byte(canon))
	k := []byte("AWS4" + t.r.Secret)
	for _, p := range []string{day, t.r.Region, "s3", "aws4_request", "AWS4-HMAC-SHA256\n" + stamp + "\n" + scope + "\n" + hex.EncodeToString(ch[:])} {
		m := hmac.New(sha256.New, k)
		m.Write([]byte(p))
		k = m.Sum(nil)
	}
	req.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential="+t.r.AccessKey+"/"+scope+",SignedHeaders="+signed+",Signature="+hex.EncodeToString(k))
	res, err := t.hc.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	if res.StatusCode/100 != 2 {
		text := s3Error(b)
		code, _, _ := strings.Cut(text, ":")
		return nil, nil, &s3Answer{status: res.StatusCode, code: code, text: text}
	}
	return res.Header, b, nil
}

// s3Answer is a refusal of the storage.
type s3Answer struct {
	status     int
	code, text string
}

func (e *s3Answer) Error() string {
	if e.text == "" {
		return fmt.Sprintf("the storage answered %d", e.status)
	}
	return fmt.Sprintf("the storage answered %d: %s", e.status, e.text)
}

// s3Error reads the storage's error answer ("" = it is none).
func s3Error(b []byte) string {
	var e struct {
		XMLName xml.Name `xml:"Error"`
		Code    string   `xml:"Code"`
		Message string   `xml:"Message"`
	}
	if xml.Unmarshal(b, &e) != nil || e.Code == "" {
		return ""
	}
	if len(e.Message) > 300 {
		e.Message = strings.ToValidUTF8(e.Message[:300], "") + "…"
	}
	return strings.TrimSpace(e.Code + ": " + e.Message)
}

// s3Escape is the signature's own percent-encoding (a / stays).
func s3Escape(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("-_.~/", c) >= 0 {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

func s3Query(q url.Values) string {
	var out []string
	for k, vs := range q {
		for _, v := range vs {
			out = append(out, s3Escape(k)+"="+strings.ReplaceAll(s3Escape(v), "/", "%2F"))
		}
	}
	sort.Strings(out)
	return strings.Join(out, "&")
}
