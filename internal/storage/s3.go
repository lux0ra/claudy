package storage

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"macshot-go/internal/netpolicy"
	"net"
	"net/http"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	s3MultipartThreshold int64 = 64 << 20 // 64 MiB
	s3MultipartPartSize  int64 = 16 << 20 // 16 MiB
	s3UnsignedPayload          = "UNSIGNED-PAYLOAD"
)

type S3Config struct {
	ProviderPreset    string // aws, r2, oci, b2, minio, wasabi, spaces, hetzner, custom
	Endpoint          string
	Region            string
	AccessKeyID       string
	SecretAccessKey   string
	SessionToken      string
	ForcePathStyle    bool
	ScreenshotsBucket string
	VideosBucket      string
	FilesBucket       string
}

type S3Storage struct {
	client       *http.Client
	cfg          S3Config
	baseEndpoint string
	useHTTPS     bool
	hostPort     string
}

func NewS3Storage(cfg S3Config) (*S3Storage, error) {
	cfg.ProviderPreset = strings.ToLower(strings.TrimSpace(cfg.ProviderPreset))
	if cfg.ProviderPreset == "" {
		cfg.ProviderPreset = "custom"
	}
	cfg.AccessKeyID = strings.TrimSpace(cfg.AccessKeyID)
	cfg.SecretAccessKey = strings.TrimSpace(cfg.SecretAccessKey)
	cfg.SessionToken = strings.TrimSpace(cfg.SessionToken)
	if cfg.AccessKeyID == "" || cfg.SecretAccessKey == "" {
		return nil, errors.New("S3 access_key_id and secret_access_key are required")
	}
	if hasCtrlOrWS(cfg.AccessKeyID) || hasCtrl(cfg.SecretAccessKey) || hasCtrl(cfg.SessionToken) {
		return nil, errors.New("S3 credentials contain invalid control characters")
	}

	cfg.Region = strings.TrimSpace(cfg.Region)
	if cfg.Region == "" {
		if cfg.ProviderPreset == "r2" {
			cfg.Region = "auto"
		} else {
			cfg.Region = "us-east-1"
		}
	}
	if !validS3Region(cfg.Region) {
		return nil, errors.New("invalid S3 region")
	}

	cfg.Endpoint = strings.TrimSpace(cfg.Endpoint)
	if cfg.Endpoint == "" {
		cfg.Endpoint = DefaultS3EndpointForPreset(cfg.ProviderPreset, cfg.Region)
	}
	if cfg.Endpoint == "" {
		return nil, errors.New("S3 endpoint is required for this provider")
	}
	ep := strings.TrimRight(cfg.Endpoint, "/")
	if strings.ContainsAny(ep, "\r\n\x00?#") {
		return nil, errors.New("invalid characters in S3 endpoint")
	}

	useHTTPS := true
	rawAuthority := ep
	if rest, ok := strings.CutPrefix(ep, "https://"); ok {
		rawAuthority, _, _ = strings.Cut(rest, "/")
		useHTTPS = true
	} else if rest, ok := strings.CutPrefix(ep, "http://"); ok {
		rawAuthority, _, _ = strings.Cut(rest, "/")
		useHTTPS = false
	} else {
		rawAuthority, _, _ = strings.Cut(ep, "/")
	}
	if rawAuthority == "" || strings.Contains(rawAuthority, "@") {
		return nil, errors.New("invalid S3 endpoint authority")
	}

	hostPort, err := normalizeS3HostPort(rawAuthority, useHTTPS)
	if err != nil {
		return nil, err
	}
	if isBlockedMetadataHost(hostPort) {
		return nil, errors.New("S3 endpoint targets a blocked metadata address")
	}

	plainHost := extractPlainHost(hostPort)
	if ip, err := netip.ParseAddr(plainHost); err == nil && blockedS3IP(ip, cfg.ProviderPreset, plainHost) {
		return nil, errors.New("S3 destination denied")
	}
	if !useHTTPS && !allowsPlainHTTP(cfg.ProviderPreset, plainHost) {
		return nil, errors.New("S3 endpoint must use https:// for managed cloud providers")
	}
	if cfg.ProviderPreset == "minio" || cfg.ProviderPreset == "oci" || strings.Contains(hostPort, ":") {
		cfg.ForcePathStyle = true
	} else if _, err := netip.ParseAddr(plainHost); err == nil {
		cfg.ForcePathStyle = true
	}

	cfg.ScreenshotsBucket = strings.TrimSpace(cfg.ScreenshotsBucket)
	cfg.VideosBucket = strings.TrimSpace(cfg.VideosBucket)
	cfg.FilesBucket = strings.TrimSpace(cfg.FilesBucket)
	if cfg.ScreenshotsBucket == "" {
		cfg.ScreenshotsBucket = "screenshots"
	}
	if cfg.VideosBucket == "" {
		cfg.VideosBucket = cfg.ScreenshotsBucket
	}
	if cfg.FilesBucket == "" {
		cfg.FilesBucket = cfg.ScreenshotsBucket
	}
	if err := ValidateS3Bucket(cfg.ScreenshotsBucket); err != nil {
		return nil, err
	}
	if err := ValidateS3Bucket(cfg.VideosBucket); err != nil {
		return nil, err
	}
	if err := ValidateS3Bucket(cfg.FilesBucket); err != nil {
		return nil, err
	}

	scheme := "https"
	if !useHTTPS {
		scheme = "http"
	}
	baseEndpoint := scheme + "://" + hostPort

	dialer := &net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}
	tr := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, derr := net.SplitHostPort(addr)
			if derr != nil {
				return nil, derr
			}
			if isBlockedMetadataHost(host) {
				return nil, errors.New("S3 target metadata host blocked")
			}
			if ip, perr := netip.ParseAddr(host); perr == nil {
				if blockedS3IP(ip, cfg.ProviderPreset, plainHost) {
					return nil, errors.New("S3 target metadata IP blocked")
				}
				return dialer.DialContext(ctx, network, net.JoinHostPort(ip.Unmap().String(), port))
			}
			ips, lerr := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
			if lerr != nil {
				return nil, fmt.Errorf("S3 DNS lookup failed: %w", lerr)
			}
			if len(ips) == 0 {
				return nil, errors.New("S3 DNS lookup returned no addresses")
			}
			var chosen netip.Addr
			for _, ip := range ips {
				if blockedS3IP(ip, cfg.ProviderPreset, plainHost) {
					return nil, errors.New("S3 resolved metadata IP blocked")
				}
				if !chosen.IsValid() {
					chosen = ip
				}
			}
			return dialer.DialContext(ctx, network, net.JoinHostPort(chosen.Unmap().String(), port))
		},
		TLSHandshakeTimeout: 10 * time.Second, ResponseHeaderTimeout: 45 * time.Second,
		MaxIdleConns:        16,
		MaxIdleConnsPerHost: 8,
		IdleConnTimeout:     60 * time.Second,
	}
	client := &http.Client{
		Transport: tr, Timeout: 30 * time.Minute,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	return &S3Storage{
		client:       client,
		cfg:          cfg,
		baseEndpoint: baseEndpoint,
		useHTTPS:     useHTTPS,
		hostPort:     hostPort,
	}, nil
}

func (s *S3Storage) Type() string                                             { return TypeOCI }
func (s *S3Storage) Provider() string                                         { return "s3" }
func (s *S3Storage) ProviderPreset() string                                   { return s.cfg.ProviderPreset }
func (s *S3Storage) Region() string                                           { return s.cfg.Region }
func (s *S3Storage) Endpoint() string                                         { return s.baseEndpoint }
func (s *S3Storage) Namespace() string                                        { return "" }
func (s *S3Storage) HasLifecycleDeleteRules(_ context.Context, _ string) (bool, error) {
	return false, nil
}

func (s *S3Storage) Destination(bucket string) string {
	return "s3/" + s.baseEndpoint + "/" + s.cfg.Region + "/" + s.resolveBucket(bucket)
}

func (s *S3Storage) resolveBucket(logicalBucket string) string {
	switch logicalBucket {
	case "videos":
		return s.cfg.VideosBucket
	case "files":
		return s.cfg.FilesBucket
	case "screenshots":
		return s.cfg.ScreenshotsBucket
	default:
		return ""
	}
}

func (s *S3Storage) buildURL(rawBucket, key string) (fullURL, host, canonicalURI string) {
	scheme := "https"
	if !s.useHTTPS {
		scheme = "http"
	}
	if rawBucket == "" {
		return scheme + "://" + s.hostPort + "/", s.hostPort, "/"
	}
	encKey := ""
	if key != "" {
		encKey = awsEncodeURIPath(strings.TrimPrefix(key, "/"))
	}
	if s.cfg.ForcePathStyle || strings.Contains(rawBucket, ".") {
		if encKey == "" {
			canonicalURI = "/" + rawBucket
		} else {
			canonicalURI = "/" + rawBucket + "/" + encKey
		}
		return scheme + "://" + s.hostPort + canonicalURI, s.hostPort, canonicalURI
	}
	host = rawBucket + "." + s.hostPort
	if encKey == "" {
		canonicalURI = "/"
	} else {
		canonicalURI = "/" + encKey
	}
	return scheme + "://" + host + canonicalURI, host, canonicalURI
}

func canonicalQueryString(queryPairs [][2]string) string {
	// Canonical query sorted by key then value
	encodedPairs := make([][2]string, len(queryPairs))
	for i, kv := range queryPairs {
		encodedPairs[i] = [2]string{awsPercentEncode(kv[0], false), awsPercentEncode(kv[1], false)}
	}
	sort.Slice(encodedPairs, func(i, j int) bool {
		if encodedPairs[i][0] == encodedPairs[j][0] {
			return encodedPairs[i][1] < encodedPairs[j][1]
		}
		return encodedPairs[i][0] < encodedPairs[j][0]
	})
	var qBuf strings.Builder
	for i, kv := range encodedPairs {
		if i > 0 {
			qBuf.WriteByte('&')
		}
		qBuf.WriteString(kv[0])
		qBuf.WriteByte('=')
		qBuf.WriteString(kv[1])
	}
	return qBuf.String()
}
func (s *S3Storage) signRequest(req *http.Request, host, canonicalURI string, queryPairs [][2]string, payloadHash string, extraHeaders [][2]string) {
	now := time.Now().UTC()
	amzDate := now.Format("20060102T150405Z")
	dateStamp := now.Format("20060102")

	canonicalQuery := canonicalQueryString(queryPairs)
	hdrMap := map[string]string{
		"host":                 host,
		"x-amz-content-sha256": payloadHash,
		"x-amz-date":           amzDate,
	}
	if s.cfg.SessionToken != "" {
		hdrMap["x-amz-security-token"] = s.cfg.SessionToken
	}
	for _, kv := range extraHeaders {
		lk := strings.ToLower(strings.TrimSpace(kv[0]))
		v := strings.TrimSpace(kv[1])
		hdrMap[lk] = v
		req.Header.Set(kv[0], v)
	}

	req.Host = host
	req.Header.Set("x-amz-content-sha256", payloadHash)
	req.Header.Set("x-amz-date", amzDate)
	if s.cfg.SessionToken != "" {
		req.Header.Set("x-amz-security-token", s.cfg.SessionToken)
	}

	keys := make([]string, 0, len(hdrMap))
	for k := range hdrMap {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var canHdrs, signedHdrs strings.Builder
	for i, k := range keys {
		canHdrs.WriteString(k)
		canHdrs.WriteByte(':')
		canHdrs.WriteString(hdrMap[k])
		canHdrs.WriteByte('\n')
		if i > 0 {
			signedHdrs.WriteByte(';')
		}
		signedHdrs.WriteString(k)
	}
	signedHdrStr := signedHdrs.String()

	canonicalRequest := req.Method + "\n" +
		canonicalURI + "\n" +
		canonicalQuery + "\n" +
		canHdrs.String() + "\n" +
		signedHdrStr + "\n" +
		payloadHash

	reqHash := sha256.Sum256([]byte(canonicalRequest))
	scope := dateStamp + "/" + s.cfg.Region + "/s3/aws4_request"
	stringToSign := "AWS4-HMAC-SHA256\n" + amzDate + "\n" + scope + "\n" + hex.EncodeToString(reqHash[:])

	kDate := hmacSHA256([]byte("AWS4"+s.cfg.SecretAccessKey), []byte(dateStamp))
	kRegion := hmacSHA256(kDate, []byte(s.cfg.Region))
	kService := hmacSHA256(kRegion, []byte("s3"))
	kSigning := hmacSHA256(kService, []byte("aws4_request"))
	sig := hex.EncodeToString(hmacSHA256(kSigning, []byte(stringToSign)))

	authVal := fmt.Sprintf(
		"AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s",
		s.cfg.AccessKeyID, scope, signedHdrStr, sig,
	)
	req.Header.Set("Authorization", authVal)
}

func (s *S3Storage) doSignedRequest(
	ctx context.Context,
	method string,
	rawBucket, key string,
	query [][2]string,
	payloadHash string,
	extra [][2]string,
	body io.Reader,
	contentLength int64,
) (*http.Response, error) {
	if rawBucket == "" && key != "" {
		return nil, ErrInvalidPath
	}
	baseURL, host, uri := s.buildURL(rawBucket, key)
	targetURL := baseURL
	var dummyReq http.Request
	dummyReq.Method = method
	dummyReq.Header = make(http.Header, 8)
	s.signRequest(&dummyReq, host, uri, query, payloadHash, extra)

	if len(query) > 0 {
		targetURL = baseURL + "?" + canonicalQueryString(query)
	}
	req, err := http.NewRequestWithContext(ctx, method, targetURL, body)
	if err != nil {
		return nil, err
	}
	req.Host = host
	req.Header = dummyReq.Header
	if contentLength >= 0 {
		req.ContentLength = contentLength
	}
	if method == http.MethodGet && key != "" {
		// A large download may legitimately outlive the request timeout.
		// Bound stalls independently of object size and client throughput.
		client := *s.client
		client.Timeout = 0
		stream, cancel := context.WithCancel(ctx)
		timer := time.AfterFunc(90*time.Second, cancel)
		resp, err := client.Do(req.WithContext(stream))
		if err != nil {
			timer.Stop()
			cancel()
			return nil, err
		}
		resp.Body = &downloadBody{ReadCloser: resp.Body, timer: timer, cancel: cancel}
		return resp, nil
	}
	return s.client.Do(req)
}

type downloadBody struct {
	io.ReadCloser
	timer   *time.Timer
	cancel  context.CancelFunc
	refresh time.Time
}

func (b *downloadBody) Read(buf []byte) (int, error) {
	n, err := b.ReadCloser.Read(buf)
	if now := time.Now(); n > 0 && !now.Before(b.refresh) {
		b.timer.Reset(90 * time.Second)
		b.refresh = now.Add(10 * time.Second)
	}
	return n, err
}
func (b *downloadBody) Close() error {
	b.timer.Stop()
	b.cancel()
	return b.ReadCloser.Close()
}

func (s *S3Storage) Put(ctx context.Context, bucket, name string, r io.ReadSeeker, size int64, contentType string) (ObjectMeta, error) {
	if err := validateS3ObjectKey(name); err != nil {
		return ObjectMeta{}, err
	}
	rawBucket := s.resolveBucket(bucket)
	if rawBucket == "" {
		return ObjectMeta{}, ErrInvalidPath
	}
	return s.putBucket(ctx, rawBucket, name, r, size, contentType)
}

// PutBackup accepts a physical bucket, never a media category.
func (s *S3Storage) PutBackup(ctx context.Context, bucket, name string, r io.ReadSeeker, size int64, ct string) (ObjectMeta, error) {
	if err := ValidateS3Bucket(bucket); err != nil {
		return ObjectMeta{}, err
	}
	if err := validateS3ObjectKey(name); err != nil {
		return ObjectMeta{}, err
	}
	return s.putBucket(ctx, bucket, name, r, size, ct)
}
func (s *S3Storage) putBucket(ctx context.Context, rawBucket, name string, r io.ReadSeeker, size int64, contentType string) (ObjectMeta, error) {
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return ObjectMeta{}, err
	}
	if size <= s3MultipartThreshold {
		return s.putSingle(ctx, rawBucket, name, io.LimitReader(r, size), size, contentType)
	}
	return s.putMultipart(ctx, rawBucket, name, r, size, contentType)
}

func (s *S3Storage) putSingle(ctx context.Context, rawBucket, name string, body io.Reader, size int64, contentType string) (ObjectMeta, error) {
	ct := strings.TrimSpace(contentType)
	if ct == "" {
		ct = "application/octet-stream"
	}
	extra := [][2]string{{"Content-Type", ct}, {"If-None-Match", "*"}}
	resp, err := s.doSignedRequest(ctx, http.MethodPut, rawBucket, name, nil, s3UnsignedPayload, extra, io.NopCloser(body), size)
	if err != nil {
		return ObjectMeta{}, fmt.Errorf("s3 put failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return ObjectMeta{}, fmt.Errorf("s3 put HTTP %d: %s", resp.StatusCode, truncateErr(string(errBody)))
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	return ObjectMeta{
		Size:         size,
		ContentType:  ct,
		ETag:         strings.TrimSpace(resp.Header.Get("ETag")),
		LastModified: time.Now().UTC(),
	}, nil
}

func (s *S3Storage) putMultipart(ctx context.Context, rawBucket, name string, r io.ReadSeeker, size int64, contentType string) (ObjectMeta, error) {
	ct := strings.TrimSpace(contentType)
	if ct == "" {
		ct = "application/octet-stream"
	}
	uploadMarker := rand.Text()
	emptyHash := sha256Hex(nil)
	initResp, err := s.doSignedRequest(ctx, http.MethodPost, rawBucket, name, [][2]string{{"uploads", ""}}, emptyHash, [][2]string{{"Content-Type", ct}, {"X-Amz-Meta-Claudy-Upload", uploadMarker}}, nil, 0)
	if err != nil {
		return ObjectMeta{}, fmt.Errorf("s3 init multipart failed: %w", err)
	}
	initBody, _ := io.ReadAll(io.LimitReader(initResp.Body, 1<<20))
	_ = initResp.Body.Close()
	if initResp.StatusCode < 200 || initResp.StatusCode >= 300 {
		return ObjectMeta{}, fmt.Errorf("s3 init multipart HTTP %d: %s", initResp.StatusCode, truncateErr(string(initBody)))
	}
	uploadID := extractXMLTag(string(initBody), "UploadId")
	if uploadID == "" {
		return ObjectMeta{}, errors.New("s3 init multipart missing UploadId")
	}

	type completedPart struct {
		num  int
		etag string
	}
	var parts []completedPart
	var offset int64
	partNum := 1
	for offset < size {
		partLen := min(s3MultipartPartSize, size-offset)
		q := [][2]string{
			{"partNumber", strconv.Itoa(partNum)},
			{"uploadId", uploadID},
		}
		pResp, perr := s.doSignedRequest(ctx, http.MethodPut, rawBucket, name, q, s3UnsignedPayload, nil, io.NopCloser(io.LimitReader(r, partLen)), partLen)
		if perr != nil {
			s.abortMultipart(context.Background(), rawBucket, name, uploadID)
			return ObjectMeta{}, fmt.Errorf("s3 part %d failed: %w", partNum, perr)
		}
		pErrBody, _ := io.ReadAll(io.LimitReader(pResp.Body, 512))
		_ = pResp.Body.Close()
		if pResp.StatusCode < 200 || pResp.StatusCode >= 300 {
			s.abortMultipart(context.Background(), rawBucket, name, uploadID)
			return ObjectMeta{}, fmt.Errorf("s3 part %d HTTP %d: %s", partNum, pResp.StatusCode, truncateErr(string(pErrBody)))
		}
		etag := strings.TrimSpace(pResp.Header.Get("ETag"))
		if etag == "" {
			s.abortMultipart(context.Background(), rawBucket, name, uploadID)
			return ObjectMeta{}, errors.New("missing multipart part ETag")
		}
		parts = append(parts, completedPart{num: partNum, etag: etag})
		offset += partLen
		partNum++
	}

	var xmlBuf strings.Builder
	xmlBuf.WriteString("<CompleteMultipartUpload>")
	for _, p := range parts {
		fmt.Fprintf(&xmlBuf, "<Part><PartNumber>%d</PartNumber><ETag>%s</ETag></Part>", p.num, xmlEscape(p.etag))
	}
	xmlBuf.WriteString("</CompleteMultipartUpload>")
	xmlBytes := []byte(xmlBuf.String())
	xmlHash := sha256Hex(xmlBytes)

	compResp, cerr := s.doSignedRequest(
		ctx,
		http.MethodPost,
		rawBucket,
		name,
		[][2]string{{"uploadId", uploadID}},
		xmlHash,
		[][2]string{{"Content-Type", "application/xml"}, {"If-None-Match", "*"}},
		bytes.NewReader(xmlBytes),
		int64(len(xmlBytes)),
	)
	if cerr != nil {
		if meta, ok := s.verifyCompletion(ctx, rawBucket, name, size, uploadMarker); ok {
			return meta, nil
		}
		s.abortMultipart(context.Background(), rawBucket, name, uploadID)
		return ObjectMeta{}, fmt.Errorf("s3 complete multipart failed: %w", cerr)
	}
	compBody, readErr := io.ReadAll(io.LimitReader(compResp.Body, (1<<20)+1))
	_ = compResp.Body.Close()
	if compResp.StatusCode < 200 || compResp.StatusCode >= 300 {
		s.abortMultipart(context.Background(), rawBucket, name, uploadID)
		return ObjectMeta{}, fmt.Errorf("s3 complete multipart HTTP %d: %s", compResp.StatusCode, truncateErr(string(compBody)))
	}
	var result struct {
		XMLName xml.Name
		ETag    string
		Error   *struct{}
	}
	parseErr := xml.Unmarshal(compBody, &result)
	if result.XMLName.Local == "Error" || result.Error != nil {
		s.abortMultipart(context.Background(), rawBucket, name, uploadID)
		return ObjectMeta{}, errors.New("S3 rejected multipart completion")
	}
	if readErr != nil || len(compBody) > 1<<20 || parseErr != nil || result.XMLName.Local != "CompleteMultipartUploadResult" || strings.TrimSpace(result.ETag) == "" {
		if meta, ok := s.verifyCompletion(ctx, rawBucket, name, size, uploadMarker); ok {
			return meta, nil
		}
		s.abortMultipart(context.Background(), rawBucket, name, uploadID)
		return ObjectMeta{}, errors.New("S3 multipart completion failed or could not be verified")
	}
	etag := result.ETag
	return ObjectMeta{
		Size:         size,
		ContentType:  ct,
		ETag:         etag,
		LastModified: time.Now().UTC(),
	}, nil
}

func (s *S3Storage) verifyCompletion(ctx context.Context, bucket, name string, size int64, marker string) (ObjectMeta, bool) {
	check, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	meta, e := s.headBucket(check, bucket, name, marker)
	return meta, e == nil && meta.Size == size && meta.ETag != ""
}

func (s *S3Storage) abortMultipart(ctx context.Context, rawBucket, name, uploadID string) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	resp, err := s.doSignedRequest(ctx, http.MethodDelete, rawBucket, name, [][2]string{{"uploadId", uploadID}}, sha256Hex(nil), nil, nil, 0)
	if err == nil && resp != nil {
		_ = resp.Body.Close()
	}
}

func (s *S3Storage) Head(ctx context.Context, bucket, name string) (ObjectMeta, error) {
	if err := validateS3ObjectKey(name); err != nil {
		return ObjectMeta{}, err
	}
	rawBucket := s.resolveBucket(bucket)
	return s.headBucket(ctx, rawBucket, name, "")
}
func (s *S3Storage) headBucket(ctx context.Context, rawBucket, name, marker string) (ObjectMeta, error) {
	resp, err := s.doSignedRequest(ctx, http.MethodHead, rawBucket, name, nil, sha256Hex(nil), nil, nil, 0)
	if err != nil {
		return ObjectMeta{}, fmt.Errorf("s3 head failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return ObjectMeta{}, ErrNotFound
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return ObjectMeta{}, fmt.Errorf("s3 head HTTP %d", resp.StatusCode)
	}
	if marker != "" && resp.Header.Get("X-Amz-Meta-Claudy-Upload") != marker {
		return ObjectMeta{}, errors.New("multipart upload identity mismatch")
	}
	meta := ObjectMeta{
		ContentType: strings.TrimSpace(resp.Header.Get("Content-Type")),
		ETag:        strings.TrimSpace(resp.Header.Get("ETag")),
	}
	if cl := resp.Header.Get("Content-Length"); cl != "" {
		meta.Size, _ = strconv.ParseInt(cl, 10, 64)
	}
	if lm := resp.Header.Get("Last-Modified"); lm != "" {
		if t, err := http.ParseTime(lm); err == nil {
			meta.LastModified = t.UTC()
		}
	}
	return meta, nil
}

func (s *S3Storage) Get(ctx context.Context, bucket, name string, opts GetOptions) (*ObjectResult, error) {
	if err := validateS3ObjectKey(name); err != nil {
		return nil, err
	}
	rawBucket := s.resolveBucket(bucket)
	var extra [][2]string
	if opts.Range != "" {
		extra = append(extra, [2]string{"Range", opts.Range})
	}
	if opts.IfNoneMatch != "" {
		extra = append(extra, [2]string{"If-None-Match", opts.IfNoneMatch})
	}
	resp, err := s.doSignedRequest(ctx, http.MethodGet, rawBucket, name, nil, sha256Hex(nil), extra, nil, 0)
	if err != nil {
		return nil, fmt.Errorf("s3 get failed: %w", err)
	}
	switch resp.StatusCode {
	case http.StatusNotModified:
		_ = resp.Body.Close()
		return nil, ErrNotModified
	case http.StatusNotFound:
		_ = resp.Body.Close()
		return nil, ErrNotFound
	case http.StatusRequestedRangeNotSatisfiable:
		_ = resp.Body.Close()
		return nil, ErrRangeNotSatisfied
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		_ = resp.Body.Close()
		return nil, fmt.Errorf("s3 get HTTP %d", resp.StatusCode)
	}

	meta := ObjectMeta{
		ContentType: strings.TrimSpace(resp.Header.Get("Content-Type")),
		ETag:        strings.TrimSpace(resp.Header.Get("ETag")),
	}
	if resp.ContentLength >= 0 {
		meta.Size = resp.ContentLength
	}
	if lm := resp.Header.Get("Last-Modified"); lm != "" {
		if t, err := http.ParseTime(lm); err == nil {
			meta.LastModified = t.UTC()
		}
	}
	return &ObjectResult{
		Meta:         meta,
		Body:         resp.Body,
		ContentRange: strings.TrimSpace(resp.Header.Get("Content-Range")),
		StatusCode:   resp.StatusCode,
	}, nil
}

func (s *S3Storage) Delete(ctx context.Context, bucket, name string) error {
	if err := validateS3ObjectKey(name); err != nil {
		return err
	}
	rawBucket := s.resolveBucket(bucket)
	resp, err := s.doSignedRequest(ctx, http.MethodDelete, rawBucket, name, nil, sha256Hex(nil), nil, nil, 0)
	if err != nil {
		return fmt.Errorf("s3 delete failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound || (resp.StatusCode >= 200 && resp.StatusCode < 300) {
		return nil
	}
	return fmt.Errorf("s3 delete HTTP %d", resp.StatusCode)
}

func (s *S3Storage) ListBuckets(ctx context.Context) ([]OCIBucketInfo, error) {
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	resp, err := s.doSignedRequest(cctx, http.MethodGet, "", "", nil, sha256Hex(nil), nil, nil, 0)
	if err != nil {
		return nil, fmt.Errorf("s3 list buckets failed: %w", err)
	}
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, (4<<20)+1))
	_ = resp.Body.Close()
	if readErr != nil || len(body) > 4<<20 {
		return nil, errors.New("incomplete or oversized S3 listing")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("s3 list buckets HTTP %d: %s", resp.StatusCode, truncateErr(string(body)))
	}
	var parsed struct {
		XMLName xml.Name `xml:"ListAllMyBucketsResult"`
		Buckets []struct {
			Name string `xml:"Name"`
		} `xml:"Buckets>Bucket"`
	}
	if err := xml.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("invalid S3 bucket listing: %w", err)
	}
	out := make([]OCIBucketInfo, 0, len(parsed.Buckets))
	for _, b := range parsed.Buckets {
		n := strings.TrimSpace(b.Name)
		if n != "" {
			out = append(out, OCIBucketInfo{Name: n})
		}
	}
	return out, nil
}

func (s *S3Storage) ListAll(ctx context.Context, bucket string) ([]OCIObjectInfo, error) {
	var items []OCIObjectInfo
	err := s.ListPages(ctx, bucket, func(page []OCIObjectInfo) error {
		items = append(items, page...)
		return nil
	})
	return items, err
}

func (s *S3Storage) ListPages(ctx context.Context, bucket string, fn func([]OCIObjectInfo) error) error {
	rawBucket := s.resolveBucket(bucket)
	if rawBucket == "" {
		return ErrInvalidPath
	}
	token := ""
	seen := map[string]bool{}
	for {
		q := [][2]string{{"list-type", "2"}, {"max-keys", "1000"}}
		if token != "" {
			q = append(q, [2]string{"continuation-token", token})
		}
		resp, err := s.doSignedRequest(ctx, http.MethodGet, rawBucket, "", q, sha256Hex(nil), nil, nil, 0)
		if err != nil {
			return fmt.Errorf("s3 list objects failed: %w", err)
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, (8<<20)+1))
		_ = resp.Body.Close()
		if readErr != nil || len(body) > 8<<20 {
			return errors.New("incomplete or oversized S3 listing")
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return fmt.Errorf("s3 list objects HTTP %d", resp.StatusCode)
		}
		var parsed struct {
			XMLName               xml.Name `xml:"ListBucketResult"`
			IsTruncated           bool     `xml:"IsTruncated"`
			NextContinuationToken string   `xml:"NextContinuationToken"`
			Contents              []struct {
				Key          string `xml:"Key"`
				Size         int64  `xml:"Size"`
				ETag         string `xml:"ETag"`
				LastModified string `xml:"LastModified"`
			} `xml:"Contents"`
		}
		if err := xml.Unmarshal(body, &parsed); err != nil {
			return err
		}
		page := make([]OCIObjectInfo, 0, len(parsed.Contents))
		for _, c := range parsed.Contents {
			if !IsValidStorageName(c.Key) {
				continue
			}
			lm := time.Now().UTC()
			if c.LastModified != "" {
				if t, err := time.Parse(time.RFC3339, c.LastModified); err == nil {
					lm = t.UTC()
				}
			}
			page = append(page, OCIObjectInfo{
				Bucket:       bucket,
				Name:         c.Key,
				Size:         c.Size,
				ETag:         strings.TrimSpace(c.ETag),
				LastModified: lm,
			})
		}
		if len(page) > 0 {
			if err := fn(page); err != nil {
				return err
			}
		}
		if !parsed.IsTruncated {
			break
		}
		token = parsed.NextContinuationToken
		if token == "" || seen[token] {
			return errors.New("invalid S3 pagination")
		}
		seen[token] = true
	}
	return nil
}

func (s *S3Storage) TestBucketAccess(ctx context.Context, bucketName string) OCITestResult {
	res := OCITestResult{Region: s.cfg.Region}
	bName := strings.TrimSpace(bucketName)
	if bName == "" {
		bName = s.cfg.ScreenshotsBucket
	}
	if err := ValidateS3Bucket(bName); err != nil {
		res.Error = err.Error()
		return res
	}
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	// 1. Read probe via ListObjectsV2 max-keys=1
	rResp, rErr := s.doSignedRequest(cctx, http.MethodGet, bName, "", [][2]string{{"list-type", "2"}, {"max-keys", "1"}}, sha256Hex(nil), nil, nil, 0)
	if rErr != nil {
		res.Error = fmt.Sprintf("read check failed: %v", rErr)
		return res
	}
	_ = rResp.Body.Close()
	if rResp.StatusCode < 200 || rResp.StatusCode >= 300 {
		res.Error = fmt.Sprintf("read check HTTP %d", rResp.StatusCode)
		return res
	}
	res.CanRead = true

	// 2. Non-destructive write + delete probe
	probe := fmt.Sprintf(".claudy-probe-%d", time.Now().UnixNano())
	payload := []byte("ok")
	wResp, wErr := s.doSignedRequest(cctx, http.MethodPut, bName, probe, nil, sha256Hex(payload), [][2]string{{"Content-Type", "text/plain"}}, bytes.NewReader(payload), int64(len(payload)))
	if wErr != nil {
		res.Error = fmt.Sprintf("write check failed: %v", wErr)
		return res
	}
	_ = wResp.Body.Close()
	if wResp.StatusCode < 200 || wResp.StatusCode >= 300 {
		res.Error = fmt.Sprintf("write check HTTP %d", wResp.StatusCode)
		return res
	}
	res.CanWrite = true
	if dResp, derr := s.doSignedRequest(cctx, http.MethodDelete, bName, probe, nil, sha256Hex(nil), nil, nil, 0); derr == nil && dResp != nil {
		_ = dResp.Body.Close()
	}
	res.OK = true
	return res
}

func DefaultS3EndpointForPreset(preset, region string) string {
	r := strings.TrimSpace(region)
	if r == "" {
		r = "us-east-1"
	}
	switch strings.ToLower(strings.TrimSpace(preset)) {
	case "aws":
		return fmt.Sprintf("https://s3.%s.amazonaws.com", r)
	case "wasabi":
		return fmt.Sprintf("https://s3.%s.wasabisys.com", r)
	case "spaces":
		return fmt.Sprintf("https://%s.digitaloceanspaces.com", r)
	case "b2":
		return fmt.Sprintf("https://s3.%s.backblazeb2.com", r)
	case "hetzner":
		return fmt.Sprintf("https://%s.your-objectstorage.com", r)
	default:
		return ""
	}
}

func hmacSHA256(key, data []byte) []byte {
	m := hmac.New(sha256.New, key)
	m.Write(data)
	return m.Sum(nil)
}

func sha256Hex(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func awsEncodeURIPath(p string) string {
	return awsPercentEncode(p, true)
}

func awsPercentEncode(s string, keepSlash bool) string {
	var b strings.Builder
	b.Grow(len(s))
	const hexDigits = "0123456789ABCDEF"
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') ||
			c == '-' || c == '_' || c == '.' || c == '~' || (keepSlash && c == '/') {
			b.WriteByte(c)
		} else {
			b.WriteByte('%')
			b.WriteByte(hexDigits[c>>4])
			b.WriteByte(hexDigits[c&0x0F])
		}
	}
	return b.String()
}

func extractXMLTag(raw, tag string) string {
	dec := xml.NewDecoder(strings.NewReader(raw))
	for {
		tok, err := dec.Token()
		if err != nil {
			return ""
		}
		if se, ok := tok.(xml.StartElement); ok && se.Name.Local == tag {
			var txt string
			if dec.DecodeElement(&txt, &se) == nil {
				return strings.TrimSpace(txt)
			}
		}
	}
}

func xmlEscape(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

func hasCtrl(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			return true
		}
	}
	return false
}

func hasCtrlOrWS(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] <= 0x20 || s[i] == 0x7f {
			return true
		}
	}
	return false
}

func validS3Region(r string) bool {
	if len(r) == 0 || len(r) > 64 {
		return false
	}
	for i := 0; i < len(r); i++ {
		c := r[i]
		if !((c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

func ValidateS3Bucket(b string) error {
	t := strings.TrimSpace(b)
	if len(t) == 0 || len(t) > 63 || strings.Contains(t, "..") || strings.HasPrefix(t, ".") || strings.HasSuffix(t, ".") {
		return errors.New("invalid S3 bucket name")
	}
	for i := 0; i < len(t); i++ {
		c := t[i]
		if !((c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '.' || c == '-' || c == '_') {
			return errors.New("invalid S3 bucket name")
		}
	}
	return nil
}

func extractPlainHost(hostPort string) string {
	if strings.HasPrefix(hostPort, "[") {
		h, _, _ := strings.Cut(hostPort[1:], "]")
		return h
	}
	h, _, _ := strings.Cut(hostPort, ":")
	return h
}

func normalizeS3HostPort(authority string, useHTTPS bool) (string, error) {
	if strings.HasPrefix(authority, "[") {
		end := strings.IndexByte(authority, ']')
		if end <= 1 {
			return "", errors.New("invalid IPv6 S3 endpoint")
		}
		ipPart := authority[1:end]
		if addr, err := netip.ParseAddr(ipPart); err != nil || !addr.Is6() {
			return "", errors.New("invalid IPv6 S3 host")
		}
		rest := authority[end+1:]
		if rest == "" {
			return "[" + ipPart + "]", nil
		}
		if pStr, ok := strings.CutPrefix(rest, ":"); ok {
			port, err := strconv.ParseUint(pStr, 10, 16)
			if err != nil || port == 0 {
				return "", errors.New("invalid S3 port")
			}
			if (useHTTPS && port == 443) || (!useHTTPS && port == 80) {
				return "[" + ipPart + "]", nil
			}
			return fmt.Sprintf("[%s]:%d", ipPart, port), nil
		}
		return "", errors.New("invalid S3 IPv6 authority")
	}

	if idx := strings.LastIndexByte(authority, ':'); idx >= 0 {
		h := authority[:idx]
		pStr := authority[idx+1:]
		if h == "" || !validHostChars(h) {
			return "", errors.New("invalid S3 endpoint host")
		}
		port, err := strconv.ParseUint(pStr, 10, 16)
		if err != nil || port == 0 {
			return "", errors.New("invalid S3 port")
		}
		if (useHTTPS && port == 443) || (!useHTTPS && port == 80) {
			return h, nil
		}
		return fmt.Sprintf("%s:%d", h, port), nil
	}
	if !validHostChars(authority) {
		return "", errors.New("invalid S3 endpoint host")
	}
	return authority, nil
}

func validHostChars(h string) bool {
	for i := 0; i < len(h); i++ {
		c := h[i]
		if !((c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '.' || c == '-') {
			return false
		}
	}
	return len(h) > 0
}

func allowsPlainHTTP(preset, plainHost string) bool {
	if preset == "minio" || preset == "custom" {
		return true
	}
	h := strings.TrimSuffix(strings.ToLower(plainHost), ".")
	if h == "localhost" {
		return true
	}
	if ip, err := netip.ParseAddr(h); err == nil && ip.Unmap().IsLoopback() {
		return true
	}
	return false
}

func validateS3ObjectKey(key string) error {
	if key == "" || len(key) > 1024 || hasCtrl(key) || strings.Contains(key, "..") || strings.Contains(key, "\\") {
		return errors.New("invalid S3 object key")
	}
	return nil
}

func blockedS3IP(ip netip.Addr, preset, host string) bool {
	ip = ip.Unmap()
	if netpolicy.Blocked(ip) {
		return true
	}
	if !ip.IsLoopback() && !ip.IsPrivate() {
		return false
	}
	// MinIO may use private DNS. Custom local endpoints must be explicit.
	if preset == "minio" {
		return false
	}
	if preset != "custom" {
		return true
	}
	if strings.EqualFold(strings.TrimSuffix(host, "."), "localhost") {
		return !ip.IsLoopback()
	}
	literal, err := netip.ParseAddr(host)
	return err != nil || literal.Unmap() != ip
}

func isBlockedMetadataHost(hostPort string) bool {
	host := strings.TrimSuffix(strings.ToLower(extractPlainHost(hostPort)), ".")
	if host == "" || host == "metadata.google.internal" || host == "metadata.goog" || host == "instance-data" ||
		host == "0.0.0.0" || host == "fd00:ec2::254" || host == "100.100.100.200" ||
		strings.HasPrefix(host, "169.254.") || strings.HasPrefix(host, "fe80:") {
		return true
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		return netpolicy.Blocked(ip)
	}
	return false
}

func truncateErr(s string) string {
	if len(s) <= 200 {
		return s
	}
	return s[:200]
}

func (s *S3Storage) SameLocation(other *S3Storage) bool {
	a, b := s.cfg, other.cfg
	return s.baseEndpoint == other.baseEndpoint && a.Region == b.Region && a.ScreenshotsBucket == b.ScreenshotsBucket && a.VideosBucket == b.VideosBucket && a.FilesBucket == b.FilesBucket
}
