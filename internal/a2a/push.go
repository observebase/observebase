package a2a

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"strings"

	wire "github.com/a2aproject/a2a-go/v2/a2a"

	"github.com/observebase/observebase/internal/opaquetoken"
)

const (
	bearerPrefix = "bearer "
)

func NewPushToken() (token string, hash []byte) {
	token, hash, _ = opaquetoken.New(opaquetoken.PushTokenPrefix)
	return token, hash
}

func VerifyPush(authorization string, hash []byte) bool {
	if len(hash) == 0 || len(authorization) < len(bearerPrefix) || !strings.EqualFold(authorization[:len(bearerPrefix)], bearerPrefix) {
		return false
	}
	token := authorization[len(bearerPrefix):]
	if !opaquetoken.Shaped(token, opaquetoken.PushTokenPrefix) {
		return false
	}
	return subtle.ConstantTimeCompare(opaquetoken.Hash(token), hash) == 1
}

type Delivery struct {
	Event Event
	Key   string
}

func ReadPush(body []byte) (Delivery, error) {
	var resp wire.StreamResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return Delivery{}, ErrInvalidPush
	}
	ev := eventOf(resp.Event)
	if ev.TaskID == "" {
		return Delivery{}, ErrInvalidPush
	}
	sum := sha256.Sum256(body)
	return Delivery{Event: ev, Key: ev.TaskID + "\x00" + hex.EncodeToString(sum[:])}, nil
}
