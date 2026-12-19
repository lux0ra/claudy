package storage

import (
	"errors"
	"testing"
)

type fakeOCIServiceError struct {
	status  int
	code    string
	message string
}

func (e fakeOCIServiceError) Error() string           { return e.message }
func (e fakeOCIServiceError) GetHTTPStatusCode() int  { return e.status }
func (e fakeOCIServiceError) GetMessage() string      { return e.message }
func (e fakeOCIServiceError) GetCode() string         { return e.code }
func (e fakeOCIServiceError) GetOpcRequestID() string { return "req-test" }

func TestIsLifecyclePolicyNotFoundDistinguishesPermissions(t *testing.T) {
	if !isLifecyclePolicyNotFound(fakeOCIServiceError{status: 404, code: "LifecyclePolicyNotFound", message: "no policy"}) {
		t.Fatal("404 LifecyclePolicyNotFound must be treated as absent policy")
	}
	for _, tc := range []error{
		fakeOCIServiceError{status: 404, code: "NotAuthorizedOrNotFound", message: "denied or missing"},
		fakeOCIServiceError{status: 404, code: "BucketNotFound", message: "bucket missing or denied"},
		fakeOCIServiceError{status: 404, code: "NamespaceNotFound", message: "ns missing"},
		fakeOCIServiceError{status: 403, code: "NotAuthorized", message: "forbidden"},
		errors.New("network timeout"),
	} {
		if isLifecyclePolicyNotFound(tc) {
			t.Fatalf("error %v must NOT be treated as absent lifecycle policy", tc)
		}
	}
}
