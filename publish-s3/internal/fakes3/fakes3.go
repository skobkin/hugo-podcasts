// Package fakes3 is a small in-memory S3 server for tests. It can fail in ways
// that a real service cannot be made to fail on demand.
//
// It knows only the path-style operations that the publisher may send, and does
// not verify request signatures.
package fakes3

import (
	"crypto/md5"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"encoding/xml"
	"fmt"
	"io"
	"log"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
)

const (
	minPartSize = 5 << 20
	unexpected  = "Unexpected"
)

// Object is a stored object. Header holds Content-Type, Cache-Control,
// Content-Encoding, Content-Disposition and X-Amz-Meta-*.
type Object struct {
	Body   []byte
	Header http.Header
}

func (o Object) clone() Object {
	return Object{Body: slices.Clone(o.Body), Header: o.Header.Clone()}
}

// Request is one received request. Status is 0 if it got no response.
type Request struct {
	Op, Key string
	Header  http.Header
	Status  int
}

// Fault changes how one request is handled. The zero value changes nothing.
type Fault struct {
	Status        int    // answer with this S3 XML error and do nothing
	Code, Message string // content of that error
	DropBefore    bool   // close the connection without doing anything
	DropAfter     bool   // do the operation, then close the connection without a response
	Before        func() // runs just before the operation, outside of the lock
	Hang          bool   // wait until the client goes away
	ErrorIn200    bool   // CompleteMultipartUpload: 200 with an error document, no object
}

type upload struct {
	key    string
	header http.Header
	parts  map[int][]byte
}

// Server is a fake S3 service with one bucket. Set the exported fields before
// the first request.
type Server struct {
	// Hook sees every request before it is handled. n is the number of earlier
	// requests with the same Op and Key.
	Hook             func(r *Request, n int) Fault
	IgnoreConditions bool // behave like a service that ignores If-None-Match
	DropMetadata     bool // store objects without X-Amz-Meta-*

	t      testing.TB
	bucket string
	server *httptest.Server
	done   chan struct{} // ends hanging requests when the test is over

	mu       sync.Mutex
	objects  map[string]Object
	uploads  map[string]*upload
	lastID   int
	requests []*Request
}

// New starts a server that is closed when the test ends.
func New(t testing.TB, bucket string) *Server {
	s := newServer(t, bucket)
	s.server.Start()
	return s
}

// NewTLS is New with HTTPS. A client has to trust CertPEM.
func NewTLS(t testing.TB, bucket string) *Server {
	s := newServer(t, bucket)
	// Some tests end connections on purpose.
	s.server.Config.ErrorLog = log.New(io.Discard, "", 0)
	s.server.StartTLS()
	return s
}

// CertPEM is the certificate of a server made by NewTLS.
func (s *Server) CertPEM() []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: s.server.Certificate().Raw})
}

// Client returns an HTTP client that reaches the server.
func (s *Server) Client() *http.Client { return s.server.Client() }

func newServer(t testing.TB, bucket string) *Server {
	s := &Server{t: t, bucket: bucket, done: make(chan struct{}),
		objects: map[string]Object{}, uploads: map[string]*upload{}}
	s.server = httptest.NewUnstartedServer(http.HandlerFunc(s.serve))
	t.Cleanup(func() {
		close(s.done)
		s.server.CloseClientConnections()
		s.server.Close()
	})
	return s
}

// URL is the endpoint of the server.
func (s *Server) URL() string { return s.server.URL }

// Put stores an object directly, as another publisher would.
func (s *Server) Put(key string, o Object) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.objects[key] = o.clone()
}

// Object returns a copy of a stored object.
func (s *Server) Object(key string) (Object, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	o, ok := s.objects[key]
	return o.clone(), ok
}

// Keys returns the keys of all objects, sorted.
func (s *Server) Keys() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Sorted(maps.Keys(s.objects))
}

// Requests returns the requests in order of arrival.
func (s *Server) Requests() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	list := make([]Request, len(s.requests))
	for i, r := range s.requests {
		list[i] = *r
		list[i].Header = r.Header.Clone()
	}
	return list
}

// ResetRequests forgets the requests, also for the n of Hook.
func (s *Server) ResetRequests() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.requests = nil
}

// Writes counts the requests that are neither HEAD nor GET.
func (s *Server) Writes() int {
	n := 0
	for _, r := range s.Requests() {
		if r.Op != "HeadBucket" && r.Op != "HeadObject" && r.Op != "GetObject" {
			n++
		}
	}
	return n
}

// OpenUploads returns the keys of unfinished multipart uploads, sorted.
func (s *Server) OpenUploads() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var keys []string
	for _, u := range s.uploads {
		keys = append(keys, u.key)
	}
	slices.Sort(keys)
	return keys
}

// classify names the operation. Anything the publisher must never send is
// Unexpected.
func classify(method, key string, q url.Values, h http.Header) string {
	for name := range h {
		if name == "X-Amz-Acl" || strings.HasPrefix(name, "X-Amz-Grant-") || name == "X-Amz-Copy-Source" {
			return unexpected
		}
	}
	q.Del("x-id") // the SDK only names the operation with it
	params := strings.Join(slices.Sorted(maps.Keys(q)), "&")
	switch {
	case method == http.MethodHead && params == "" && key == "":
		return "HeadBucket"
	case key == "":
	case method == http.MethodHead && params == "":
		return "HeadObject"
	case method == http.MethodGet && params == "":
		return "GetObject"
	case method == http.MethodPut && params == "":
		return "PutObject"
	case method == http.MethodPut && params == "partNumber&uploadId":
		return "UploadPart"
	case method == http.MethodPost && params == "uploads":
		return "CreateMultipartUpload"
	case method == http.MethodPost && params == "uploadId":
		return "CompleteMultipartUpload"
	case method == http.MethodDelete && params == "uploadId":
		return "AbortMultipartUpload"
	}
	return unexpected
}

type response struct {
	status int
	header http.Header
	body   []byte
}

func xmlResponse(status int, v any) response {
	body, err := xml.Marshal(v)
	if err != nil {
		panic(err)
	}
	return response{status, http.Header{"Content-Type": {"application/xml"}}, body}
}

func errorResponse(status int, code, message string) response {
	return xmlResponse(status, struct {
		XMLName       xml.Name `xml:"Error"`
		Code, Message string
	}{Code: code, Message: message})
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	// The escaped path is decoded once, so that keys stay literal.
	bucket, rawKey, _ := strings.Cut(strings.TrimPrefix(r.URL.EscapedPath(), "/"), "/")
	key, err := url.PathUnescape(rawKey)
	if err != nil {
		key = rawKey
	}
	query := r.URL.Query()
	req := &Request{Op: classify(r.Method, key, query, r.Header), Key: key, Header: r.Header.Clone()}
	if req.Op == unexpected {
		s.t.Errorf("fakes3: unexpected request %s %s with header %v", r.Method, r.URL, r.Header)
	}

	s.mu.Lock()
	n := 0
	for _, earlier := range s.requests {
		if earlier.Op == req.Op && earlier.Key == req.Key {
			n++
		}
	}
	s.requests = append(s.requests, req)
	seen := *req
	s.mu.Unlock()

	var fault Fault
	if s.Hook != nil {
		seen.Header = req.Header.Clone()
		fault = s.Hook(&seen, n)
	}
	// Reading everything first answers Expect: 100-continue, and lets the
	// server notice when a hanging client goes away.
	body, err := io.ReadAll(r.Body)
	if err != nil || fault.DropBefore {
		panic(http.ErrAbortHandler)
	}
	if fault.Hang {
		select {
		case <-r.Context().Done():
		case <-s.done:
		}
		panic(http.ErrAbortHandler)
	}

	var res response
	if fault.Status != 0 {
		res = errorResponse(fault.Status, fault.Code, fault.Message)
	} else {
		if fault.Before != nil {
			fault.Before()
		}
		res = s.handle(req.Op, bucket, key, query, r.Header, body, fault)
	}
	if fault.DropAfter {
		panic(http.ErrAbortHandler)
	}

	s.mu.Lock()
	req.Status = res.status
	s.mu.Unlock()
	maps.Copy(w.Header(), res.header)
	if r.Method == http.MethodHead {
		if res.status != http.StatusOK {
			w.Header().Del("Content-Type")
		}
		w.WriteHeader(res.status)
		return
	}
	w.WriteHeader(res.status)
	w.Write(res.body)
}

// handle does the operation. It holds the lock throughout, so that a condition
// and its commit are atomic.
func (s *Server) handle(op, bucket, key string, q url.Values, h http.Header, body []byte, fault Fault) response {
	if !strings.HasPrefix(h.Get("Authorization"), "AWS4-HMAC-SHA256") {
		return errorResponse(403, "AccessDenied", "Access Denied")
	}
	if bucket != s.bucket {
		return errorResponse(404, "NoSuchBucket", "The bucket does not exist")
	}
	if op == "PutObject" || op == "UploadPart" {
		if res := checkDigests(h, body); res.status != 0 {
			return res
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	id := q.Get("uploadId")
	up := s.uploads[id]
	if op == "UploadPart" || op == "CompleteMultipartUpload" || op == "AbortMultipartUpload" {
		if up == nil || up.key != key {
			return errorResponse(404, "NoSuchUpload", "The upload does not exist")
		}
	}

	switch op {
	case "HeadBucket":
		return response{status: 200}
	case "HeadObject", "GetObject":
		o, ok := s.objects[key]
		if !ok {
			return errorResponse(404, "NoSuchKey", "The key does not exist") // serve drops the body for HEAD
		}
		header := o.Header.Clone()
		if header.Get("Content-Type") == "" {
			header["Content-Type"] = nil
		}
		header.Set("Content-Length", strconv.Itoa(len(o.Body)))
		header.Set("ETag", etag(o.Body))
		return response{status: 200, header: header, body: o.Body}
	case "PutObject":
		return s.commit(key, h, h, body, etag(body))
	case "CreateMultipartUpload":
		s.lastID++
		id = "upload-" + strconv.Itoa(s.lastID)
		s.uploads[id] = &upload{key: key, header: h.Clone(), parts: map[int][]byte{}}
		return xmlResponse(200, struct {
			XMLName               xml.Name `xml:"InitiateMultipartUploadResult"`
			Bucket, Key, UploadId string
		}{Bucket: bucket, Key: key, UploadId: id})
	case "UploadPart":
		number, err := strconv.Atoi(q.Get("partNumber"))
		if err != nil || number < 1 || number > 10000 {
			return errorResponse(400, "InvalidArgument", "Part number must be from 1 to 10000")
		}
		up.parts[number] = body
		return response{status: 200, header: http.Header{"Etag": {etag(body)}}}
	case "CompleteMultipartUpload":
		if fault.ErrorIn200 {
			return errorResponse(200, "InternalError", "Injected failure")
		}
		return s.complete(bucket, id, up, h, body)
	case "AbortMultipartUpload":
		delete(s.uploads, id)
		return response{status: 204}
	}
	return errorResponse(501, "NotImplemented", "Unexpected operation")
}

func checkDigests(h http.Header, body []byte) response {
	declared := h.Get("X-Amz-Content-Sha256")
	if declared == "UNSIGNED-PAYLOAD" || strings.HasPrefix(declared, "STREAMING-") {
		return errorResponse(501, "NotImplemented", "A real payload hash is required")
	}
	if sum := sha256.Sum256(body); declared != hex.EncodeToString(sum[:]) {
		return errorResponse(400, "XAmzContentSHA256Mismatch", "The payload hash does not match")
	}
	sum := md5.Sum(body)
	if declared := h.Get("Content-Md5"); declared != "" && declared != base64.StdEncoding.EncodeToString(sum[:]) {
		return errorResponse(400, "BadDigest", "The Content-MD5 does not match")
	}
	return response{}
}

func etag(body []byte) string {
	return fmt.Sprintf(`"%x"`, md5.Sum(body))
}

// commit stores an object unless the condition of the request forbids it. The
// caller holds the lock.
func (s *Server) commit(key string, request, object http.Header, body []byte, tag string) response {
	if _, exists := s.objects[key]; exists && !s.IgnoreConditions && request.Get("If-None-Match") == "*" {
		return errorResponse(412, "PreconditionFailed", "At least one precondition did not hold")
	}
	header := http.Header{}
	for name, values := range object {
		switch {
		case name == "Content-Type", name == "Cache-Control", name == "Content-Encoding", name == "Content-Disposition",
			strings.HasPrefix(name, "X-Amz-Meta-") && !s.DropMetadata:
			header[name] = slices.Clone(values)
		}
	}
	s.objects[key] = Object{Body: body, Header: header}
	return response{status: 200, header: http.Header{"Etag": {tag}}}
}

func (s *Server) complete(bucket, id string, up *upload, h http.Header, body []byte) response {
	var request struct {
		Parts []struct {
			PartNumber int
			ETag       string
		} `xml:"Part"`
	}
	if xml.Unmarshal(body, &request) != nil || len(request.Parts) == 0 {
		return errorResponse(400, "MalformedXML", "The list of parts is not valid")
	}
	var data, sums []byte
	last, size := 0, 0
	for i, p := range request.Parts {
		part, ok := up.parts[p.PartNumber]
		switch {
		case p.PartNumber <= last:
			return errorResponse(400, "InvalidPartOrder", "Part numbers must ascend")
		case !ok || strings.Trim(p.ETag, `"`) != strings.Trim(etag(part), `"`):
			return errorResponse(400, "InvalidPart", "A part is missing or has another ETag")
		}
		last = p.PartNumber
		if i == 0 {
			size = len(part)
		}
		if i < len(request.Parts)-1 {
			if len(part) < minPartSize {
				return errorResponse(400, "EntityTooSmall", "A part is smaller than 5 MiB")
			}
			if len(part) != size {
				return errorResponse(400, "InvalidPart", "All parts but the last must have one size")
			}
		}
		data = append(data, part...)
		sum := md5.Sum(part)
		sums = append(sums, sum[:]...)
	}
	tag := fmt.Sprintf(`"%x-%d"`, md5.Sum(sums), len(request.Parts))
	res := s.commit(up.key, h, up.header, data, tag)
	if res.status != 200 {
		return res
	}
	delete(s.uploads, id)
	return xmlResponse(200, struct {
		XMLName           xml.Name `xml:"CompleteMultipartUploadResult"`
		Bucket, Key, ETag string
	}{Bucket: bucket, Key: up.key, ETag: tag})
}
