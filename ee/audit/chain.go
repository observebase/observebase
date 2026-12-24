package audit

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/observebase/observebase/pkg/extension"
)

type Hash [sha256.Size]byte

func (h Hash) String() string { return hex.EncodeToString(h[:]) }

var emptyChain = Hash(sha256.Sum256([]byte("observebase audit chain v1")))

type link struct {
	N          int64
	At         extension.AuditPosition
	EventID    uuid.UUID
	OccurredAt time.Time
	Digest     Hash
}

func linkOf(n int64, e extension.AuditEvent) link {
	return link{N: n, At: e.At, EventID: e.ID, OccurredAt: e.OccurredAt, Digest: sha256.Sum256(e.Canonical)}
}

func (l link) holds(e extension.AuditEvent) bool {
	return l.EventID == e.ID && l.OccurredAt.Equal(e.OccurredAt) && l.Digest == Hash(sha256.Sum256(e.Canonical))
}

func (h Hash) next(l link) Hash {
	b := make([]byte, 0, 128)
	b = append(b, h[:]...)
	b = binary.BigEndian.AppendUint64(b, uint64(l.N)) //nolint:gosec // a fixed-width encoding of the number, not arithmetic
	b = binary.BigEndian.AppendUint64(b, l.At.Xid)
	b = binary.BigEndian.AppendUint64(b, uint64(l.At.Seq)) //nolint:gosec // a fixed-width encoding of the number, not arithmetic
	b = append(b, l.EventID[:]...)
	b = binary.BigEndian.AppendUint64(b, uint64(l.OccurredAt.UnixMicro()))
	b = append(b, l.Digest[:]...)
	return sha256.Sum256(b)
}

type Checkpoint struct {
	Number        int64
	LastLink      int64
	Hash          Hash
	DroppedBefore time.Time
	LateSince     time.Time
	SignedAt      time.Time
	KeyID         string
	Signature     []byte
}

func (c Checkpoint) lateSince(previous Checkpoint, links []link) time.Time {
	since := c.SignedAt
	if previous.Number > 0 {
		since = previous.SignedAt
	}
	for _, l := range links {
		if l.OccurredAt.Before(since) {
			since = l.OccurredAt
		}
	}
	if c.SignedAt.Sub(since) <= lateAfter {
		return time.Time{}
	}
	return since.UTC()
}

func (c Checkpoint) message() []byte {
	return fmt.Appendf(nil, "observebase audit checkpoint v1\nnumber %d\nevents %d\nhash %s\ndropped before %s\nlate since %s\nsigned at %s\nkey %s\n",
		c.Number, c.LastLink, c.Hash, stamp(c.DroppedBefore), stamp(c.LateSince), stamp(c.SignedAt), c.KeyID)
}

func stamp(t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	return t.UTC().Format("2006-01-02T15:04:05.000000Z")
}
