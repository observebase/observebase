package datasource

import (
	"errors"
	"slices"
)

const (
	KindQuery  = "query"
	KindImport = "import"
	KindTools  = "tools"
)

var ErrBadCheck = errors.New("a check records a failure kind only when it failed, and only a known kind")

func ValidCheck(ok bool, failureKind string) error {
	if failureKind == "" {
		return nil
	}
	if ok || !slices.Contains(FailureKinds, FailureKind(failureKind)) {
		return ErrBadCheck
	}
	return nil
}
