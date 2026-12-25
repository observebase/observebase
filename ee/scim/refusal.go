package scim

import "net/http"

type refusal struct {
	status int
	kind   string
	detail string
}

func (r *refusal) Error() string { return r.detail }

var (
	errInvalidSyntax = &refusal{http.StatusBadRequest, "invalidSyntax", "the request is not valid SCIM"}
	errInvalidValue  = &refusal{http.StatusBadRequest, "invalidValue", "a value is missing or not valid"}
	errInvalidPath   = &refusal{http.StatusBadRequest, "invalidPath", "the path is not supported"}
	errUnknownMember = &refusal{http.StatusBadRequest, "invalidValue", "a member is not a user of this identity provider"}
	errNoTarget      = &refusal{http.StatusBadRequest, "noTarget", "a removal needs a path"}
)
