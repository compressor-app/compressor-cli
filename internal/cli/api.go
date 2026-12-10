package cli

// The HTTP side: the Compressor API (upload, fetch, jobs, account), the
// dashboard endpoints behind `cmpsr login`, and downloads.

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	mathrand "math/rand"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

var UserAgent = fmt.Sprintf("cmpsr/%s go/%s %s-%s", Version, strings.TrimPrefix(runtime.Version(), "go"), runtime.GOOS, runtime.GOARCH)

var retryable = map[int]bool{408: true, 409: true, 429: true, 500: true, 502: true, 503: true}

const maxRetryAfter = 60

// No overall timeout here: each request brings its own, and a synchronous job
// may hold the connection for ten minutes.
var httpClient = &http.Client{}

// FileInfo describes the input or the output of a job. Fields the CLI does not
// know are kept and printed back as the API sent them.
type FileInfo struct {
	Name   string
	Format string
	Size   float64

	raw json.RawMessage
}

func (f *FileInfo) UnmarshalJSON(data []byte) error {
	var fields struct {
		Name   string  `json:"name"`
		Format string  `json:"format"`
		Size   float64 `json:"size"`
	}

	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}

	f.Name, f.Format, f.Size = fields.Name, fields.Format, fields.Size
	f.raw = append(json.RawMessage(nil), data...)

	return nil
}

func (f FileInfo) MarshalJSON() ([]byte, error) {
	if f.raw != nil {
		return f.raw, nil
	}

	return encodeJSON(NewOM("name", f.Name, "format", f.Format, "size", f.Size))
}

type JobError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Job is a job as the API reports it. Status is enqueued, processing, completed or failed.
type Job struct {
	ID     string    `json:"id"`
	Status string    `json:"status"`
	URL    *string   `json:"url"`
	Input  *FileInfo `json:"input"`
	Output *FileInfo `json:"output"`
	Error  *JobError `json:"error"`
}

type Quota struct {
	Limit     float64  `json:"limit"`
	Used      float64  `json:"used"`
	Remaining float64  `json:"remaining"`
	ResetsAt  *float64 `json:"resets_at"`
}

type Account struct {
	Account struct {
		ID          string   `json:"id"`
		MaxFileSize *float64 `json:"max_file_size"`
	} `json:"account"`
	Key struct {
		Name   string `json:"name"`
		Prefix string `json:"prefix"`
	} `json:"key"`
	Quota *Quota `json:"quota"`

	// The answer as the API sent it, for --json.
	Raw *OM `json:"-"`
}

type FieldError struct {
	Field   string
	Message string
}

// APIError is an error response of the API or the dashboard.
type APIError struct {
	Message    string
	Status     int
	Code       string
	RequestID  string
	Errors     []FieldError
	RetryAfter float64
}

func (e *APIError) Error() string {
	return e.Message
}

func newAPIError(status int, raw []byte, headers http.Header) *APIError {
	err := &APIError{Status: status, Message: fmt.Sprintf("HTTP %d", status)}

	fields, _ := parseBody(raw).(*OM)

	if message, ok := fields.Str("message"); ok && message != "" {
		err.Message = message
	}

	err.Code, _ = fields.Str("code")

	if id, ok := fields.Str("id"); ok {
		err.RequestID = id
	} else if headers != nil {
		err.RequestID = headers.Get("X-Request-Id")
	}

	if list, _ := fields.Get("errors"); list != nil {
		if entries, ok := list.([]any); ok {
			for _, entry := range entries {
				if object, ok := entry.(*OM); ok {
					field, _ := object.Get("field")
					message, _ := object.Get("message")

					err.Errors = append(err.Errors, FieldError{Field: show(field), Message: show(message)})
				}
			}
		}
	}

	if headers != nil {
		if seconds, parseErr := strconv.ParseFloat(headers.Get("Retry-After"), 64); parseErr == nil && seconds > 0 && !math.IsInf(seconds, 0) {
			err.RetryAfter = seconds
		}
	}

	return err
}

// NetworkError means the request never got an answer: no network, DNS, refused, timed out.
type NetworkError struct {
	Message string
	// The job is still running after the time we were willing to wait.
	StillRunning bool
}

func (e *NetworkError) Error() string {
	return e.Message
}

// JobFailedError means the job ran and failed.
type JobFailedError struct {
	Job *Job
}

func (e *JobFailedError) Error() string {
	if e.Job.Error != nil && e.Job.Error.Message != "" {
		return e.Job.Error.Message
	}

	return "Processing failed"
}

// parseBody returns the JSON value of a body, or the text itself.
func parseBody(raw []byte) any {
	value, err := decodeOrdered(raw)

	if err != nil {
		return string(raw)
	}

	return value
}

// reason says why a request got no answer, in words.
func reason(err error) string {
	var dnsError *net.DNSError

	if errors.As(err, &dnsError) {
		return "the server could not be found. Check your internet connection."
	}

	text := strings.ToLower(err.Error())

	if errors.Is(err, syscall.ECONNREFUSED) || strings.Contains(text, "connection refused") || strings.Contains(text, "actively refused") {
		return "the connection was refused."
	}

	if errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.EPIPE) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) || strings.Contains(text, "forcibly closed") {
		return "the connection was closed unexpectedly."
	}

	var certificateError *tls.CertificateVerificationError
	var unknownAuthority x509.UnknownAuthorityError
	var invalidCertificate x509.CertificateInvalidError
	var hostnameError x509.HostnameError

	if errors.As(err, &certificateError) || errors.As(err, &unknownAuthority) || errors.As(err, &invalidCertificate) || errors.As(err, &hostnameError) {
		return "the server's certificate could not be verified."
	}

	var netError net.Error

	if errors.As(err, &netError) && netError.Timeout() {
		return "the connection timed out."
	}

	var urlError *url.Error

	if errors.As(err, &urlError) {
		return urlError.Err.Error()
	}

	return err.Error()
}

func sleep(ctx context.Context, duration time.Duration) error {
	timer := time.NewTimer(duration)
	defer timer.Stop()

	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func backoff(attempt int) time.Duration {
	base := math.Min(8000, 500*math.Pow(2, float64(attempt)))

	return time.Duration(base*(0.75+mathrand.Float64()*0.5)) * time.Millisecond
}

type rawResponse struct {
	Status  int
	Headers http.Header
	Body    []byte
}

func (r *rawResponse) ok() bool {
	return r.Status >= 200 && r.Status < 300
}

// withRetries runs a request, again after a failure that is worth retrying.
func withRetries(ctx context.Context, send func() (*rawResponse, error), retries int, onRetry func(attempt int, why string)) ([]byte, error) {
	for attempt := 0; ; attempt++ {
		response, err := send()

		if err != nil {
			var networkError *NetworkError

			if ctx.Err() != nil || !errors.As(err, &networkError) || attempt >= retries {
				return nil, err
			}

			if onRetry != nil {
				onRetry(attempt+1, err.Error())
			}

			if err := sleep(ctx, backoff(attempt)); err != nil {
				return nil, err
			}

			continue
		}

		if response.ok() {
			return response.Body, nil
		}

		apiError := newAPIError(response.Status, response.Body, response.Headers)

		if attempt >= retries || !retryable[response.Status] {
			return nil, apiError
		}

		delay := backoff(attempt)

		if (response.Status == 409 || response.Status == 429) && apiError.RetryAfter > 0 {
			if apiError.RetryAfter > maxRetryAfter {
				return nil, apiError
			}

			delay = time.Duration(apiError.RetryAfter * float64(time.Second))
		}

		if onRetry != nil {
			onRetry(attempt+1, apiError.Message)
		}

		if err := sleep(ctx, delay); err != nil {
			return nil, err
		}
	}
}

type ClientOptions struct {
	APIKey string
	APIURL string
	// Negative keeps the default of 2.
	Retries int
	// Seconds a submit may take before the CLI gives up on the connection. Zero keeps the default of 630.
	Timeout float64
	Context context.Context
}

// SubmitHooks tell the caller how a submit is going. Any of them may be nil.
type SubmitHooks struct {
	IdempotencyKey string
	// Bytes of the file sent so far.
	OnUpload func(sent, total int64)
	// The request is on its way and the API is working on the file.
	OnProcessing func()
	// The synchronous wait ran out; the job is polled from here.
	OnPolling func(job *Job)
	OnRetry   func(attempt int, why string)
}

type Client struct {
	APIURL string

	apiKey  string
	retries int
	timeout time.Duration
	ctx     context.Context
}

func NewClient(options ClientOptions) *Client {
	client := &Client{
		APIURL:  trimURL(options.APIURL),
		apiKey:  options.APIKey,
		retries: 2,
		timeout: 630 * time.Second,
		ctx:     options.Context,
	}

	if options.Retries >= 0 {
		client.retries = options.Retries
	}

	if options.Timeout > 0 {
		client.timeout = time.Duration(options.Timeout * float64(time.Second))
	}

	if client.ctx == nil {
		client.ctx = context.Background()
	}

	return client
}

func (c *Client) Account() (*Account, error) {
	data, err := c.get("/v1/account")

	if err != nil {
		return nil, err
	}

	account := &Account{}

	if err := json.Unmarshal(data, account); err != nil {
		return nil, &NetworkError{Message: "the API sent an answer that could not be read."}
	}

	account.Raw, _ = parseBody(data).(*OM)

	return account, nil
}

func (c *Client) Job(id string) (*Job, error) {
	data, err := c.get("/v1/jobs/" + url.PathEscape(id))

	if err != nil {
		return nil, err
	}

	return normalize(data), nil
}

// Wait polls until the job is completed or failed.
func (c *Client) Wait(id string, onPoll func(job *Job), timeout time.Duration) (*Job, error) {
	started := time.Now()
	delay := time.Second

	for {
		job, err := c.Job(id)

		if err != nil {
			return nil, err
		}

		if job.Status == "completed" {
			return job, nil
		}

		if job.Status == "failed" {
			return nil, &JobFailedError{Job: job}
		}

		if onPoll != nil {
			onPoll(job)
		}

		if time.Since(started) > timeout {
			return nil, &NetworkError{Message: fmt.Sprintf("Job %s did not finish within %.0f seconds.", id, timeout.Seconds()), StillRunning: true}
		}

		if err := sleep(c.ctx, delay); err != nil {
			return nil, err
		}

		delay = min(5*time.Second, delay*3/2)
	}
}

const defaultWait = 900 * time.Second

// FetchURL is POST /v1/fetch: the API downloads the file from a URL.
func (c *Client) FetchURL(source string, options *OM, hooks SubmitHooks) (*Job, error) {
	body, err := encodeJSON(options.Clone().Set("url", source))

	if err != nil {
		return nil, err
	}

	key := hooks.IdempotencyKey

	if key == "" {
		key = newUUID()
	}

	if hooks.OnProcessing != nil {
		hooks.OnProcessing()
	}

	return c.finish(func() ([]byte, error) {
		return withRetries(c.ctx, func() (*rawResponse, error) {
			return c.send("POST", "/v1/fetch", body, map[string]string{"Content-Type": "application/json", "Idempotency-Key": key}, c.timeout)
		}, c.retries, hooks.OnRetry)
	}, options, hooks)
}

// UploadSource is a file on disk (Path and Size), or bytes already in memory (Data).
type UploadSource struct {
	Path string
	Size int64
	Data []byte
}

// Upload is POST /v1/upload.
func (c *Client) Upload(file UploadSource, filename string, options *OM, hooks SubmitHooks) (*Job, error) {
	boundary := "----cmpsr-" + newUUID()
	key := hooks.IdempotencyKey

	if key == "" {
		key = newUUID()
	}

	size := file.Size

	if file.Path == "" {
		size = int64(len(file.Data))
	}

	// The options travel as a part with a JSON content type and no file
	// name; a part with a file name would be counted as a second file.
	var head bytes.Buffer

	if options.Len() > 0 {
		fmt.Fprintf(&head, "--%s\r\nContent-Disposition: form-data; name=\"data\"\r\nContent-Type: application/json\r\n\r\n%s\r\n", boundary, toJSON(options))
	}

	fmt.Fprintf(&head, "--%s\r\nContent-Disposition: form-data; name=\"file\"; filename=\"%s\"\r\nContent-Type: application/octet-stream\r\n\r\n", boundary, escapeQuoted(filename))

	tail := []byte("\r\n--" + boundary + "--\r\n")
	total := int64(head.Len()) + size + int64(len(tail))

	send := func() (*rawResponse, error) {
		var source io.Reader

		if file.Path != "" {
			opened, err := os.Open(file.Path)

			if err != nil {
				return nil, err
			}

			defer opened.Close()

			source = opened
		} else {
			source = bytes.NewReader(file.Data)
		}

		counted := &countingReader{reader: source, onRead: func(sent int64) {
			if hooks.OnUpload != nil {
				hooks.OnUpload(min(sent, size), size)
			}
		}}

		body := &notifyingReader{reader: io.MultiReader(bytes.NewReader(head.Bytes()), counted, bytes.NewReader(tail)), onEnd: hooks.OnProcessing}

		ctx, cancel := context.WithTimeout(c.ctx, c.timeout)
		defer cancel()

		request, err := http.NewRequestWithContext(ctx, "POST", c.APIURL+"/v1/upload", body)

		if err != nil {
			return nil, &NetworkError{Message: err.Error()}
		}

		request.ContentLength = total
		request.Header.Set("Accept", "application/json")
		request.Header.Set("Authorization", "Bearer "+c.apiKey)
		request.Header.Set("User-Agent", UserAgent)
		request.Header.Set("Content-Type", "multipart/form-data; boundary="+boundary)
		request.Header.Set("Idempotency-Key", key)

		if hooks.OnUpload != nil {
			hooks.OnUpload(0, size)
		}

		return do(c.ctx, ctx, request, c.timeout)
	}

	return c.finish(func() ([]byte, error) {
		return withRetries(c.ctx, send, c.retries, hooks.OnRetry)
	}, options, hooks)
}

type countingReader struct {
	reader io.Reader
	sent   int64
	onRead func(sent int64)
}

func (r *countingReader) Read(buffer []byte) (int, error) {
	count, err := r.reader.Read(buffer)

	if count > 0 {
		r.sent += int64(count)
		r.onRead(r.sent)
	}

	return count, err
}

// notifyingReader says once when everything has been read.
type notifyingReader struct {
	reader io.Reader
	onEnd  func()
	ended  bool
}

func (r *notifyingReader) Read(buffer []byte) (int, error) {
	count, err := r.reader.Read(buffer)

	if err == io.EOF && !r.ended {
		r.ended = true

		if r.onEnd != nil {
			r.onEnd()
		}
	}

	return count, err
}

// finish turns the answer to a submit into a finished job, polling if needed.
func (c *Client) finish(submit func() ([]byte, error), options *OM, hooks SubmitHooks) (*Job, error) {
	async, _ := options.Get("async")
	detached := async == true || options.Has("webhook")

	data, err := submit()

	if err != nil {
		var apiError *APIError

		// The synchronous wait ran out but the job goes on: the ID of the
		// error is the ID of the job.
		if !detached && errors.As(err, &apiError) && apiError.Status == 504 && apiError.Code == "job_timeout" && apiError.RequestID != "" {
			pending := &Job{ID: apiError.RequestID, Status: "processing"}

			if hooks.OnPolling != nil {
				hooks.OnPolling(pending)
			}

			return c.Wait(pending.ID, nil, defaultWait)
		}

		return nil, err
	}

	job := normalize(data)

	if detached || job.Status == "completed" {
		return job, nil
	}

	if job.Status == "failed" {
		return nil, &JobFailedError{Job: job}
	}

	if hooks.OnPolling != nil {
		hooks.OnPolling(job)
	}

	return c.Wait(job.ID, nil, defaultWait)
}

func (c *Client) get(path string) ([]byte, error) {
	return withRetries(c.ctx, func() (*rawResponse, error) {
		return c.send("GET", path, nil, nil, 30*time.Second)
	}, c.retries, nil)
}

func (c *Client) send(method, path string, body []byte, headers map[string]string, timeout time.Duration) (*rawResponse, error) {
	all := map[string]string{"Authorization": "Bearer " + c.apiKey}

	for name, value := range headers {
		all[name] = value
	}

	return request(c.ctx, c.APIURL+path, requestOptions{Method: method, Body: body, Headers: all, Timeout: timeout})
}

func normalize(data []byte) *Job {
	job := &Job{}

	json.Unmarshal(data, job)

	// A synchronous result has no status: it is a finished job.
	if job.Status == "" {
		job.Status = "completed"
	}

	return job
}

// The escaping browsers use for names in multipart/form-data.
func escapeQuoted(value string) string {
	return strings.NewReplacer("\r", "%0D", "\n", "%0A", `"`, "%22").Replace(value)
}

func newUUID() string {
	var b [16]byte

	rand.Read(b[:])

	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80

	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// --- Requests with a timeout --------------------------------------------------

type requestOptions struct {
	Method  string
	Body    []byte
	Headers map[string]string
	// Zero means 30 seconds.
	Timeout time.Duration
}

func request(parent context.Context, address string, options requestOptions) (*rawResponse, error) {
	timeout := options.Timeout

	if timeout == 0 {
		timeout = 30 * time.Second
	}

	method := options.Method

	if method == "" {
		method = "GET"
	}

	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()

	var body io.Reader

	if options.Body != nil {
		body = bytes.NewReader(options.Body)
	}

	req, err := http.NewRequestWithContext(ctx, method, address, body)

	if err != nil {
		return nil, &NetworkError{Message: err.Error()}
	}

	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", UserAgent)

	for name, value := range options.Headers {
		req.Header.Set(name, value)
	}

	return do(parent, ctx, req, timeout)
}

// do sends a request and reads the whole answer. parent is the context of the
// command; ctx is the same with the timeout of this request.
func do(parent, ctx context.Context, req *http.Request, timeout time.Duration) (*rawResponse, error) {
	fail := func(err error) error {
		if parent.Err() != nil {
			return parent.Err()
		}

		if ctx.Err() == context.DeadlineExceeded {
			return &NetworkError{Message: fmt.Sprintf("no answer within %.0f seconds.", timeout.Seconds())}
		}

		// A file that cannot be read is not a network problem.
		var pathError *os.PathError

		if errors.As(err, &pathError) {
			return pathError
		}

		return &NetworkError{Message: reason(err)}
	}

	response, err := httpClient.Do(req)

	if err != nil {
		return nil, fail(err)
	}

	defer response.Body.Close()

	data, err := io.ReadAll(response.Body)

	if err != nil {
		return nil, fail(err)
	}

	return &rawResponse{Status: response.StatusCode, Headers: response.Header, Body: data}, nil
}

// requestJSON is a request that must answer 2xx with a JSON object.
func requestJSON(ctx context.Context, address string, options requestOptions) (*OM, error) {
	response, err := request(ctx, address, options)

	if err != nil {
		return nil, err
	}

	if !response.ok() {
		return nil, newAPIError(response.Status, response.Body, response.Headers)
	}

	if object, ok := parseBody(response.Body).(*OM); ok {
		return object, nil
	}

	return NewOM(), nil
}

// --- Downloads --------------------------------------------------------------

// download streams a result to disk. It is written next to its destination
// under a temporary name and renamed at the end, so an interrupted download
// never leaves a broken file where a good one was expected.
func download(ctx context.Context, address, path string, onProgress func(received, total int64)) (int64, error) {
	temporary := fmt.Sprintf("%s.%d.%d.part", path, os.Getpid(), time.Now().UnixMilli())
	file, err := os.Create(temporary)

	if err != nil {
		return 0, err
	}

	received, err := pipeBody(ctx, address, file, onProgress)

	if closeErr := file.Close(); err == nil {
		err = closeErr
	}

	if err == nil {
		err = os.Rename(temporary, path)
	}

	if err != nil {
		os.Remove(temporary)

		return 0, err
	}

	return received, nil
}

// pipeBody streams a result to any writer, such as standard output. total is
// -1 when the server does not say how long the file is.
func pipeBody(ctx context.Context, address string, target io.Writer, onProgress func(received, total int64)) (int64, error) {
	fail := func(err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}

		return &NetworkError{Message: "the download failed: " + reason(err)}
	}

	req, err := http.NewRequestWithContext(ctx, "GET", address, nil)

	if err != nil {
		return 0, fail(err)
	}

	// The URL is a signed storage link, so the API key is not sent.
	req.Header.Set("User-Agent", UserAgent)

	response, err := httpClient.Do(req)

	if err != nil {
		return 0, fail(err)
	}

	defer response.Body.Close()

	if response.StatusCode < 200 || response.StatusCode >= 300 {
		data, _ := io.ReadAll(io.LimitReader(response.Body, 1<<20))

		return 0, newAPIError(response.StatusCode, data, response.Header)
	}

	total := response.ContentLength

	if total <= 0 {
		total = -1
	}

	source := &countingReader{reader: response.Body, onRead: func(received int64) {
		if onProgress != nil {
			onProgress(received, total)
		}
	}}

	received, err := io.Copy(target, source)

	if err != nil {
		// Running out of disk is the user's to fix, not the network's.
		if errors.Is(err, syscall.ENOSPC) {
			return received, err
		}

		return received, fail(err)
	}

	return received, nil
}

// --- Dashboard: `cmpsr login` -----------------------------------------------

type DeviceLogin struct {
	DeviceCode      string  `json:"device_code"`
	UserCode        string  `json:"user_code"`
	VerificationURI string  `json:"verification_uri"`
	ExpiresIn       float64 `json:"expires_in"`
	Interval        float64 `json:"interval"`
}

type DeviceToken struct {
	APIKey string `json:"api_key"`
	Key    struct {
		Name   string `json:"name"`
		Prefix string `json:"prefix"`
	} `json:"key"`
	Account struct {
		ID string `json:"id"`
	} `json:"account"`
	User struct {
		Email string `json:"email"`
	} `json:"user"`
}

var localSuffix = regexp.MustCompile(`(?i)\.(local|lan|home)$`)

func deviceName() string {
	host, _ := os.Hostname()
	name := []rune(localSuffix.ReplaceAllString(host, ""))

	if len(name) > 64 {
		name = name[:64]
	}

	if len(name) == 0 {
		return "unknown"
	}

	return string(name)
}

var jsonHeaders = map[string]string{"Content-Type": "application/json"}

func startDeviceLogin(ctx context.Context, appURL string) (*DeviceLogin, error) {
	body, _ := encodeJSON(NewOM("name", deviceName(), "client", "cmpsr/"+Version))
	response, err := request(ctx, appURL+"/cli/login", requestOptions{Method: "POST", Headers: jsonHeaders, Body: body})

	if err != nil {
		return nil, err
	}

	if !response.ok() {
		return nil, newAPIError(response.Status, response.Body, response.Headers)
	}

	login := &DeviceLogin{}

	if err := json.Unmarshal(response.Body, login); err != nil || login.DeviceCode == "" {
		return nil, &NetworkError{Message: "the dashboard sent an answer that could not be read."}
	}

	return login, nil
}

// pollDeviceLogin asks whether the request was confirmed. nil while it is still pending.
func pollDeviceLogin(ctx context.Context, appURL, deviceCode string) (*DeviceToken, error) {
	body, _ := encodeJSON(NewOM("device_code", deviceCode))
	response, err := request(ctx, appURL+"/cli/token", requestOptions{Method: "POST", Headers: jsonHeaders, Body: body})

	if err != nil {
		return nil, err
	}

	if response.ok() {
		token := &DeviceToken{}

		if err := json.Unmarshal(response.Body, token); err != nil || token.APIKey == "" {
			return nil, &NetworkError{Message: "the dashboard sent an answer that could not be read."}
		}

		return token, nil
	}

	apiError := newAPIError(response.Status, response.Body, response.Headers)

	if apiError.Code == "authorization_pending" || apiError.Code == "slow_down" {
		return nil, nil
	}

	return nil, apiError
}

// revokeKey deletes the key it is called with.
func revokeKey(ctx context.Context, appURL, apiKey string) error {
	_, err := requestJSON(ctx, appURL+"/cli/token", requestOptions{Method: "DELETE", Headers: map[string]string{"Authorization": "Bearer " + apiKey}})

	return err
}
