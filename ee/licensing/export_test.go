package licensing

import "time"

var (
	ParseTerms    = parsePayload
	ParseKeys     = parseKeys
	ParseRefusals = parseRefusals
)

func (s *Service) At(t time.Time) { s.fixedTime = &t }
