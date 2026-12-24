package licensing

import (
	"errors"
	"fmt"
	"time"
)

type Problem struct {
	Code string `json:"code"`
	What string `json:"what"`
	Fix  string `json:"fix"`
}

func (p *Problem) Error() string { return p.What + " " + p.Fix }

const (
	codeFileUnreadable = "file_unreadable"
	codeTooLarge       = "too_large"
	codeMalformed      = "malformed"
	codeNewerFormat    = "newer_format"
	codeNoKeys         = "no_keys"
	codeUnknownKey     = "unknown_key"
	codeBadSignature   = "bad_signature"
	codeWrongProduct   = "wrong_product"
	codeInvalidTerms   = "invalid_terms"
	codeTrialLimits    = "trial_limits"
	codeRefused        = "refused"
	codeEnding         = "ending"
	codeEnded          = "ended"
	codeOverLimit      = "over_limit"
	codeOlder          = "older"
	codeNotStarted     = "not_started"
	codeClockBehind    = "clock_behind"
	codeRestartNeeded  = "restart_needed"
)

const fileSetting = "OBSERVEBASE_LICENSE_FILE"

const askForNew = "Ask Observebase for a new license file and load it."

func problemOf(err error) (*Problem, bool) {
	var p *Problem
	ok := errors.As(err, &p)
	return p, ok
}

func fileUnreadable(why string) *Problem {
	return &Problem{codeFileUnreadable, "The server could not read the license file: " + why + ".", "Correct the path or the file's permissions, then restart the server."}
}

func malformed(why string) *Problem {
	return &Problem{codeMalformed, "This is not a valid license file: " + why + ".", "Use the file exactly as Observebase sent it, or ask for it again."}
}

func invalidTerms(why string) *Problem {
	return &Problem{codeInvalidTerms, "The license has terms that this version does not accept: " + why + ".", askForNew}
}

var (
	errTooLarge     = &Problem{codeTooLarge, fmt.Sprintf("The file is larger than %d KiB, so it is not a license.", MaxFileBytes>>10), "Choose the license file that Observebase sent."}
	errNewerFormat  = &Problem{codeNewerFormat, "The license uses a format that this version of Observebase does not read.", "Upgrade the server, or ask Observebase for a license in this version's format."}
	errNoKeys       = &Problem{codeNoKeys, "This build holds no license keys, so it accepts no license.", "Run an official release of the Enterprise edition."}
	errUnknownKey   = &Problem{codeUnknownKey, "The license is signed with a key that this version of Observebase does not know.", "Upgrade the server, or ask Observebase for a license signed with a current key."}
	errBadSignature = &Problem{codeBadSignature, "The license is not genuine or was changed after it was signed.", "Use the file exactly as Observebase sent it, or ask for it again."}
	errWrongProduct = &Problem{codeWrongProduct, "The license is for another product.", "Load a license for Observebase Enterprise."}
	errTrialLimits  = &Problem{codeTrialLimits, "The license is signed with a trial key, and a trial covers at most 30 days and only the trial features.", askForNew}
	errRefused      = &Problem{codeRefused, "Observebase withdrew this license.", askForNew}
	errOlder        = &Problem{codeOlder, "The license in use comes before this one, because it was issued later or this one is a trial.", "Keep the license in use, or ask Observebase for a new one."}
)

func inFile(p *Problem) *Problem {
	return &Problem{p.Code, "The file in " + fileSetting + " was not accepted. " + p.What, p.Fix}
}

func stored(p *Problem) *Problem {
	return &Problem{p.Code, "The stored license is not accepted any more. " + p.What, p.Fix}
}

func ended(at time.Time) *Problem {
	return &Problem{codeEnded, "The license ended on " + day(at) + ".", askForNew}
}

func until(readOnlyFrom time.Time) string {
	return " From " + day(readOnlyFrom) + ", " + readOnlyText + "."
}

const readOnlyNow = " Now " + readOnlyText + "."

func lapsing(p Problem, readOnlyFrom time.Time, readOnly bool) *Problem {
	if readOnly {
		p.What += readOnlyNow
	} else {
		p.What += until(readOnlyFrom)
	}
	return &p
}

func withdrawn(readOnlyFrom time.Time, readOnly bool) *Problem {
	return lapsing(*errRefused, readOnlyFrom, readOnly)
}

func endedInUse(at, readOnlyFrom time.Time, readOnly bool) *Problem {
	return lapsing(*ended(at), readOnlyFrom, readOnly)
}

func overLimit(inUse, covered int, readOnlyFrom time.Time, readOnly bool) *Problem {
	return lapsing(Problem{
		codeOverLimit, fmt.Sprintf("%d accounts are in use, and the license covers %d.", inUse, covered),
		"Deactivate accounts that nobody uses, or ask Observebase for a license that covers more.",
	}, readOnlyFrom, readOnly)
}

func ending(at time.Time) *Problem {
	return &Problem{codeEnding, "The license ends on " + day(at) + ".", askForNew}
}

func notStarted(at time.Time) *Problem {
	return &Problem{codeNotStarted, "The license starts on " + day(at) + ".", "Until then the server runs without a license. Ask Observebase for a license that starts earlier if you need it now."}
}

func clockBehind(latest time.Time) *Problem {
	return &Problem{codeClockBehind, "The database server's clock is more than a day behind the latest time this install has seen, so license dates are checked against " + day(latest) + ".", "Correct the clock of the database server."}
}

var restartNeeded = &Problem{codeRestartNeeded, "The license changes which Enterprise features this server runs.", "Restart every server of the install to apply it."}

func day(t time.Time) string { return t.UTC().Format("2 January 2006 UTC") }
