package storage

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/oracle/oci-go-sdk/v65/common"
	"github.com/oracle/oci-go-sdk/v65/common/auth"
	"github.com/oracle/oci-go-sdk/v65/identity"
	"github.com/oracle/oci-go-sdk/v65/objectstorage"
)

type OCIConfig struct {
	AuthMode          string // "instance_principal" or "config"
	ConfigPath        string
	Profile           string
	Region            string
	CompartmentOCID   string
	TenancyOCID       string
	UserOCID          string
	Fingerprint       string
	KeyFile           string
	PrivateKeyPEM     string
	ScreenshotsBucket string
	VideosBucket      string
	FilesBucket       string
}

type OCIStorage struct {
	provider          common.ConfigurationProvider
	client            objectstorage.ObjectStorageClient
	namespace         string
	region            string
	compartmentOCID   string
	screenshotsBucket string
	videosBucket      string
	filesBucket       string
}

type OCIObjectInfo struct {
	Bucket       string
	Name         string
	Size         int64
	ETag         string
	LastModified time.Time
}

type OCICompartmentInfo struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type OCIBucketInfo struct {
	Name        string `json:"name"`
	Namespace   string `json:"namespace"`
	Compartment string `json:"compartment_id"`
}

type OCITestResult struct {
	OK        bool   `json:"ok"`
	Namespace string `json:"namespace,omitempty"`
	Region    string `json:"region,omitempty"`
	CanRead   bool   `json:"can_read"`
	CanWrite  bool   `json:"can_write"`
	Error     string `json:"error,omitempty"`
}

func readSafeKeyFile(path string) (string, error) {
	t := strings.TrimSpace(path)
	if t == "" || strings.ContainsRune(t, '\x00') {
		return "", errors.New("invalid OCI key file path")
	}
	for _, seg := range strings.Split(filepath.ToSlash(t), "/") {
		if seg == ".." {
			return "", errors.New("invalid OCI key file path")
		}
	}
	info, err := os.Lstat(t)
	if err != nil {
		return "", fmt.Errorf("read oci key file: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return "", errors.New("OCI key file must be a regular non-symlink file")
	}
	if info.Size() > 64*1024 {
		return "", errors.New("OCI key file exceeds 64 KiB cap")
	}
	f, err := os.Open(t)
	if err != nil {
		return "", fmt.Errorf("read oci key file: %w", err)
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 64*1024+1))
	if err != nil {
		return "", fmt.Errorf("read oci key file: %w", err)
	}
	if len(b) > 64*1024 {
		return "", errors.New("OCI key file exceeds 64 KiB cap")
	}
	return string(b), nil
}

func buildOCIProvider(cfg OCIConfig) (common.ConfigurationProvider, error) {
	mode := strings.ToLower(strings.TrimSpace(cfg.AuthMode))
	if mode == "" {
		mode = "instance_principal"
	}
	switch mode {
	case "instance_principal":
		return auth.InstancePrincipalConfigurationProvider()
	case "config":
		if cfg.TenancyOCID != "" && cfg.UserOCID != "" && cfg.Fingerprint != "" {
			pem := cfg.PrivateKeyPEM
			if pem == "" && cfg.KeyFile != "" {
				var err error
				pem, err = readSafeKeyFile(cfg.KeyFile)
				if err != nil {
					return nil, err
				}
			}
			if pem == "" {
				return nil, errors.New("oci private key or key file is required")
			}
			return common.NewRawConfigurationProvider(cfg.TenancyOCID, cfg.UserOCID, cfg.Region, cfg.Fingerprint, pem, nil), nil
		}
		profile := cfg.Profile
		if profile == "" {
			profile = "DEFAULT"
		}
		if cfg.ConfigPath != "" {
			if isSymlink(strings.TrimSpace(cfg.ConfigPath)) {
				return nil, errors.New("OCI config file must not be a symlink")
			}
			return common.CustomProfileConfigProvider(cfg.ConfigPath, profile), nil
		}
		return common.ConfigurationProviderFromFileWithProfile("~/.oci/config", profile, "")
	default:
		return nil, fmt.Errorf("unsupported OCI auth mode %q", mode)
	}
}

func NewOCIStorage(ctx context.Context, cfg OCIConfig) (*OCIStorage, error) {
	provider, err := buildOCIProvider(cfg)
	if err != nil {
		return nil, fmt.Errorf("oci auth: %w", err)
	}
	client, err := objectstorage.NewObjectStorageClientWithConfigurationProvider(provider)
	if err != nil {
		return nil, fmt.Errorf("oci client: %w", err)
	}
	if cfg.Region != "" {
		client.SetRegion(cfg.Region)
	}
	nsCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	ns, err := client.GetNamespace(nsCtx, objectstorage.GetNamespaceRequest{})
	if err != nil || ns.Value == nil {
		return nil, fmt.Errorf("oci namespace: %w", err)
	}
	region := cfg.Region
	if region == "" {
		if r, err := provider.Region(); err == nil {
			region = r
		}
	}
	filesBucket := cfg.FilesBucket
	if filesBucket == "" {
		filesBucket = cfg.ScreenshotsBucket
	}
	return &OCIStorage{
		provider:          provider,
		client:            client,
		namespace:         *ns.Value,
		region:            region,
		compartmentOCID:   cfg.CompartmentOCID,
		screenshotsBucket: cfg.ScreenshotsBucket,
		videosBucket:      cfg.VideosBucket,
		filesBucket:       filesBucket,
	}, nil
}

func (o *OCIStorage) Type() string      { return TypeOCI }
func (o *OCIStorage) Provider() string  { return "oci" }
func (o *OCIStorage) Namespace() string { return o.namespace }
func (o *OCIStorage) Region() string    { return o.region }

func (o *OCIStorage) Destination(bucket string) string {
	return "oci/" + o.region + "/" + o.namespace + "/" + o.mapBucket(bucket)
}

func (o *OCIStorage) mapBucket(bucket string) string {
	switch bucket {
	case "videos":
		if o.videosBucket != "" {
			return o.videosBucket
		}
	case "screenshots":
		if o.screenshotsBucket != "" {
			return o.screenshotsBucket
		}
	case "files":
		if o.filesBucket != "" {
			return o.filesBucket
		}
		if o.screenshotsBucket != "" {
			return o.screenshotsBucket
		}
	}
	return bucket
}

func (o *OCIStorage) Put(ctx context.Context, bucket, name string, r io.ReadSeeker, size int64, contentType string) (ObjectMeta, error) {
	rc := io.NopCloser(r)
	res, err := o.client.PutObject(ctx, objectstorage.PutObjectRequest{
		NamespaceName: common.String(o.namespace),
		BucketName:    common.String(o.mapBucket(bucket)),
		ObjectName:    common.String(name),
		IfNoneMatch:   common.String("*"),
		ContentLength: common.Int64(size),
		ContentType:   common.String(contentType),
		PutObjectBody: rc,
	})
	if err != nil {
		return ObjectMeta{}, err
	}
	meta := ObjectMeta{
		Size:         size,
		ContentType:  contentType,
		LastModified: time.Now().UTC(),
	}
	if res.ETag != nil {
		meta.ETag = *res.ETag
	}
	return meta, nil
}

func (o *OCIStorage) Head(ctx context.Context, bucket, name string) (ObjectMeta, error) {
	res, err := o.client.HeadObject(ctx, objectstorage.HeadObjectRequest{
		NamespaceName: common.String(o.namespace),
		BucketName:    common.String(o.mapBucket(bucket)),
		ObjectName:    common.String(name),
	})
	if err != nil {
		if se, ok := common.IsServiceError(err); ok && se.GetHTTPStatusCode() == 404 {
			return ObjectMeta{}, ErrNotFound
		}
		return ObjectMeta{}, err
	}
	meta := ObjectMeta{}
	if res.ContentLength != nil {
		meta.Size = *res.ContentLength
	}
	if res.ContentType != nil {
		meta.ContentType = *res.ContentType
	}
	if res.ETag != nil {
		meta.ETag = *res.ETag
	}
	if res.LastModified != nil {
		meta.LastModified = res.LastModified.Time.UTC()
	}
	return meta, nil
}

func (o *OCIStorage) Get(ctx context.Context, bucket, name string, opts GetOptions) (*ObjectResult, error) {
	req := objectstorage.GetObjectRequest{
		NamespaceName: common.String(o.namespace),
		BucketName:    common.String(o.mapBucket(bucket)),
		ObjectName:    common.String(name),
	}
	if opts.Range != "" {
		req.Range = common.String(opts.Range)
	}
	if opts.IfNoneMatch != "" {
		req.IfNoneMatch = common.String(opts.IfNoneMatch)
	}
	res, err := o.client.GetObject(ctx, req)
	if err != nil {
		if se, ok := common.IsServiceError(err); ok {
			switch se.GetHTTPStatusCode() {
			case 304:
				return nil, ErrNotModified
			case 404:
				return nil, ErrNotFound
			case 416:
				return nil, ErrRangeNotSatisfied
			}
		}
		return nil, err
	}
	if res.RawResponse != nil && res.RawResponse.StatusCode == 304 {
		if res.Content != nil {
			_ = res.Content.Close()
		}
		return nil, ErrNotModified
	}

	meta := ObjectMeta{}
	if res.ContentLength != nil {
		meta.Size = *res.ContentLength
	}
	if res.ContentType != nil {
		meta.ContentType = *res.ContentType
	}
	if res.ETag != nil {
		meta.ETag = *res.ETag
	}
	if res.LastModified != nil {
		meta.LastModified = res.LastModified.Time.UTC()
	}
	out := &ObjectResult{
		Meta:       meta,
		Body:       res.Content,
		StatusCode: 200,
	}
	if res.ContentRange != nil {
		out.ContentRange = *res.ContentRange
		out.StatusCode = 206
	}
	return out, nil
}

func (o *OCIStorage) Delete(ctx context.Context, bucket, name string) error {
	_, err := o.client.DeleteObject(ctx, objectstorage.DeleteObjectRequest{
		NamespaceName: common.String(o.namespace),
		BucketName:    common.String(o.mapBucket(bucket)),
		ObjectName:    common.String(name),
	})
	if err != nil {
		if se, ok := common.IsServiceError(err); ok && se.GetHTTPStatusCode() == 404 {
			return nil
		}
		return err
	}
	return nil
}

func (o *OCIStorage) ListAll(ctx context.Context, bucket string) ([]OCIObjectInfo, error) {
	var items []OCIObjectInfo
	err := o.ListPages(ctx, bucket, func(page []OCIObjectInfo) error {
		items = append(items, page...)
		return nil
	})
	return items, err
}

// ListPages streams object listings page-by-page without buffering the entire bucket in memory.
func (o *OCIStorage) ListPages(ctx context.Context, bucket string, fn func([]OCIObjectInfo) error) error {
	if o == nil {
		return errors.New("oci storage not configured")
	}
	var start *string
	fields := "size,etag,timeCreated"

	for {
		res, err := o.client.ListObjects(ctx, objectstorage.ListObjectsRequest{
			NamespaceName: common.String(o.namespace),
			BucketName:    common.String(o.mapBucket(bucket)),
			Fields:        common.String(fields),
			Start:         start,
			Limit:         common.Int(500),
		})
		if err != nil {
			return err
		}
		page := make([]OCIObjectInfo, 0, len(res.Objects))
		for _, obj := range res.Objects {
			if obj.Name == nil || !IsValidStorageName(*obj.Name) {
				continue
			}
			info := OCIObjectInfo{
				Bucket: bucket,
				Name:   *obj.Name,
			}
			if obj.Size != nil {
				info.Size = *obj.Size
			}
			if obj.Etag != nil {
				info.ETag = strings.TrimSpace(*obj.Etag)
			}
			if obj.TimeCreated != nil {
				info.LastModified = obj.TimeCreated.Time.UTC()
			} else {
				info.LastModified = time.Now().UTC()
			}
			page = append(page, info)
		}
		if len(page) > 0 {
			if err := fn(page); err != nil {
				return err
			}
		}
		if res.NextStartWith == nil || *res.NextStartWith == "" {
			break
		}
		start = res.NextStartWith
	}
	return nil
}

// isLifecyclePolicyNotFound distinguishes a genuinely absent lifecycle policy
// (HTTP 404 + LifecyclePolicyNotFound) from OCI permission/bucket 404 errors
// such as NotAuthorizedOrNotFound or BucketNotFound.
func isLifecyclePolicyNotFound(err error) bool {
	se, ok := common.IsServiceError(err)
	return ok && se.GetHTTPStatusCode() == 404 && strings.EqualFold(se.GetCode(), "LifecyclePolicyNotFound")
}

// HasLifecycleDeleteRules checks whether the bucket has any enabled DELETE lifecycle rule.
// Returns (false, nil) ONLY when OCI returns 404 LifecyclePolicyNotFound, and (false, err) on
// permission errors (including 404 NotAuthorizedOrNotFound / BucketNotFound) or network failures.
func (o *OCIStorage) HasLifecycleDeleteRules(ctx context.Context, bucket string) (bool, error) {
	if o == nil {
		return false, nil
	}
	cctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	res, err := o.client.GetObjectLifecyclePolicy(cctx, objectstorage.GetObjectLifecyclePolicyRequest{
		NamespaceName: common.String(o.namespace),
		BucketName:    common.String(o.mapBucket(bucket)),
	})
	if err != nil {
		if isLifecyclePolicyNotFound(err) {
			return false, nil
		}
		return false, err
	}
	for _, rule := range res.Items {
		if rule.IsEnabled != nil && *rule.IsEnabled && rule.Action != nil && strings.EqualFold(*rule.Action, "DELETE") {
			return true, nil
		}
	}
	return false, nil
}

// ListCompartments discovers compartments if IAM permits (read-only).
func (o *OCIStorage) ListCompartments(ctx context.Context) ([]OCICompartmentInfo, error) {
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	idClient, err := identity.NewIdentityClientWithConfigurationProvider(o.provider)
	if err != nil {
		return nil, err
	}
	if o.region != "" {
		idClient.SetRegion(o.region)
	}
	tenancy, err := o.provider.TenancyOCID()
	if err != nil || tenancy == "" {
		return nil, errors.New("tenancy OCID unavailable for compartment discovery")
	}
	res, err := idClient.ListCompartments(cctx, identity.ListCompartmentsRequest{
		CompartmentId:          common.String(tenancy),
		CompartmentIdInSubtree: common.Bool(true),
		LifecycleState:         identity.CompartmentLifecycleStateActive,
	})
	if err != nil {
		return nil, err
	}
	out := []OCICompartmentInfo{{ID: tenancy, Name: "root (tenancy)"}}
	for _, item := range res.Items {
		if item.Id != nil && item.Name != nil {
			out = append(out, OCICompartmentInfo{ID: *item.Id, Name: *item.Name})
		}
	}
	return out, nil
}

// ListBuckets discovers buckets in a compartment if IAM permits (read-only).
func (o *OCIStorage) ListBuckets(ctx context.Context, compartmentID string) ([]OCIBucketInfo, error) {
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	comp := strings.TrimSpace(compartmentID)
	if comp == "" {
		comp = o.compartmentOCID
	}
	if comp == "" {
		if t, err := o.provider.TenancyOCID(); err == nil {
			comp = t
		}
	}
	if comp == "" {
		return nil, errors.New("compartment OCID required to list buckets")
	}
	res, err := o.client.ListBuckets(cctx, objectstorage.ListBucketsRequest{
		NamespaceName: common.String(o.namespace),
		CompartmentId: common.String(comp),
	})
	if err != nil {
		return nil, err
	}
	out := make([]OCIBucketInfo, 0, len(res.Items))
	for _, b := range res.Items {
		if b.Name != nil {
			out = append(out, OCIBucketInfo{
				Name:        *b.Name,
				Namespace:   o.namespace,
				Compartment: comp,
			})
		}
	}
	return out, nil
}

// TestBucketAccess verifies bucket read & write permissions without altering any bucket policies.
func (o *OCIStorage) TestBucketAccess(ctx context.Context, bucketName string) OCITestResult {
	res := OCITestResult{
		Namespace: o.namespace,
		Region:    o.region,
	}
	cctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()

	bName := strings.TrimSpace(bucketName)
	if bName == "" {
		bName = o.screenshotsBucket
	}

	if _, err := o.client.HeadBucket(cctx, objectstorage.HeadBucketRequest{
		NamespaceName: common.String(o.namespace),
		BucketName:    common.String(bName),
	}); err != nil {
		res.Error = fmt.Sprintf("bucket read check failed: %v", err)
		return res
	}
	res.CanRead = true

	// Non-destructive write + immediate delete probe
	probeName := fmt.Sprintf(".claudy-probe-%d", time.Now().UnixNano())
	payload := []byte("ok")
	if _, err := o.client.PutObject(cctx, objectstorage.PutObjectRequest{
		NamespaceName: common.String(o.namespace),
		BucketName:    common.String(bName),
		ObjectName:    common.String(probeName),
		ContentLength: common.Int64(int64(len(payload))),
		ContentType:   common.String("text/plain"),
		PutObjectBody: io.NopCloser(bytes.NewReader(payload)),
	}); err != nil {
		res.Error = fmt.Sprintf("bucket write check failed: %v", err)
		return res
	}
	res.CanWrite = true
	_, _ = o.client.DeleteObject(cctx, objectstorage.DeleteObjectRequest{
		NamespaceName: common.String(o.namespace),
		BucketName:    common.String(bName),
		ObjectName:    common.String(probeName),
	})
	res.OK = true
	return res
}
