package cli

import "fmt"

func quotedObservation(title string) string {
	if title == "" {
		return "an observation"
	}
	return "the observation " + `"` + text(title) + `"`
}

func describeObservation(e activityEvent) (string, bool) {
	d := e.Data
	target := quotedObservation(d.Title)
	switch e.Type {
	case "observation.created":
		return "started " + target, true
	case "observation.updated":
		return "edited " + target, true
	case "observation.moved":
		return "moved " + target, true
	case "observation.resolved":
		return "resolved " + target, true
	case "observation.reopened":
		return "reopened " + target, true
	case "observation.published":
		return fmt.Sprintf("published revision %d of %s", d.Revision, target), true
	case "observation.follow_up_changed":
		return "changed a follow-up of " + target, true
	}
	return describeBlock(e)
}

func describeBlock(e activityEvent) (string, bool) {
	d := e.Data
	target := quotedObservation(d.Title)
	block := text(d.BlockKind) + " block"
	switch e.Type {
	case "observation.block_added":
		if d.State == "requested" {
			return "requested a " + block + " on " + target, true
		}
		return "added a " + block + " to " + target, true
	case "observation.block_updated":
		return "changed a " + block + " on " + target, true
	case "observation.block_kept":
		return "kept a " + block + " on " + target, true
	case "observation.block_discarded":
		return "discarded a " + block + " on " + target, true
	case "observation.block_removed":
		return "removed a " + block + " from " + target, true
	case "observation.change_suggested":
		return "suggested a change to a " + block + " on " + target, true
	case "observation.change_rejected":
		return "rejected a suggested change to a " + block + " on " + target, true
	case "observation.change_withdrawn":
		return "withdrew a suggested change to a " + block + " on " + target, true
	case "observation.version_restored":
		if d.BlockKind == "" {
			return "restored an earlier version of " + target, true
		}
		return "restored an earlier version of a " + block + " on " + target, true
	}
	return "", false
}
