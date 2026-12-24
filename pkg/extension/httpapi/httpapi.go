package httpapi

import (
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/logattrs"
)

type Page = httpapi.Page

const MaxPageLimit = httpapi.MaxPageLimit

var (
	AbortError = httpapi.AbortError
	Caller     = httpapi.Caller
	DecodeBody = httpapi.DecodeBody
	UUIDParam  = httpapi.UUIDParam

	PageParams       = httpapi.PageParams
	OffsetPageParams = httpapi.OffsetPageParams
	NewPage          = httpapi.NewPage
	EncodeTimeCursor = httpapi.EncodeTimeCursor
	DecodeTimeCursor = httpapi.DecodeTimeCursor
	FormatTime       = httpapi.FormatTime

	FormatOptionalTime = httpapi.FormatOptionalTime

	ParseRole = auth.ParseRole
	Failure   = logattrs.Failure
)
