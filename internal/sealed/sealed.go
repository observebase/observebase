package sealed

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
)

const (
	PurposeDatasourceSecrets = "observebase datasource secrets v1"
	PurposeGrafanaToken      = "observebase grafana connection token v1"
	PurposeMCPSourceSecret   = "observebase context source secret v1"
	PurposeWebhookSecret     = "observebase webhook signing secret v1"
	PurposeModelProviderKey  = "observebase model provider key v1"
	PurposeA2AAgentSecret    = "observebase a2a agent secret v1"
	PurposeA2APushConfig     = "observebase a2a push config v1"
	PurposeMailPassword      = "observebase mail server password v1"
	purposeWorkspaceDataKey  = "observebase workspace data key v1"
	dataKeyBytes             = 32
	headerLen                = 7
	versionAt                = 3
	maxVersion               = 1<<31 - 1
)

var headerMagic = [versionAt]byte{0xF0, 's', 'k'}

var (
	ErrNoKey      = errors.New("no secret key is set")
	ErrUnreadable = errors.New("the sealed value cannot be read with the current secret key")
	ErrKeyLookup  = errors.New("the workspace's secret key could not be looked up")
)

func DatasourcePurpose(kind string) string {
	switch kind {
	case "import":
		return PurposeGrafanaToken
	case "tools":
		return PurposeMCPSourceSecret
	default:
		return PurposeDatasourceSecrets
	}
}

type Sealer interface {
	Set() bool
	Seal(ctx context.Context, purpose string, id pgtype.UUID, plain []byte) ([]byte, error)
	Open(ctx context.Context, purpose string, id pgtype.UUID, sealed []byte) ([]byte, error)
}

func OrUnset(s Sealer) Sealer {
	if s == nil {
		return Key(nil)
	}
	return s
}

type Key []byte

func (k Key) Set() bool {
	return len(k) > 0
}

func (k Key) aead(purpose string) (cipher.AEAD, error) {
	if !k.Set() {
		return nil, ErrNoKey
	}
	key, err := hkdf.Key(sha256.New, k, nil, purpose, 32)
	if err != nil {
		return nil, fmt.Errorf("derive secret key: %w", err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("secret cipher: %w", err)
	}
	return cipher.NewGCM(block)
}

func (k Key) seal(purpose string, aad, plain []byte) ([]byte, error) {
	aead, err := k.aead(purpose)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, aead.NonceSize())
	_, _ = rand.Read(nonce)
	return aead.Seal(nonce, nonce, plain, aad), nil
}

func (k Key) open(purpose string, aad, sealed []byte) ([]byte, error) {
	aead, err := k.aead(purpose)
	if err != nil {
		return nil, err
	}
	size := aead.NonceSize()
	if len(sealed) < size {
		return nil, ErrUnreadable
	}
	plain, err := aead.Open(nil, sealed[:size], sealed[size:], aad)
	if err != nil {
		return nil, ErrUnreadable
	}
	return plain, nil
}

func (k Key) Seal(_ context.Context, purpose string, id pgtype.UUID, plain []byte) ([]byte, error) {
	return k.seal(purpose, id.Bytes[:], plain)
}

func (k Key) Open(_ context.Context, purpose string, id pgtype.UUID, sealed []byte) ([]byte, error) {
	return k.open(purpose, id.Bytes[:], sealed)
}

type DataKey struct {
	version  uint32
	material Key
}

func (DataKey) String() string   { return "[data key]" }
func (DataKey) GoString() string { return "[data key]" }

func (d DataKey) Version() uint32 { return d.version }

func NewDataKey(version uint32) (DataKey, error) {
	if version == 0 || version > maxVersion {
		return DataKey{}, fmt.Errorf("data key version %d is out of range", version)
	}
	material := make([]byte, dataKeyBytes)
	if _, err := rand.Read(material); err != nil {
		return DataKey{}, fmt.Errorf("data key: %w", err)
	}
	return DataKey{version: version, material: material}, nil
}

func dataKeyAAD(workspaceID uuid.UUID, version uint32) []byte {
	aad := make([]byte, 0, len(workspaceID)+4)
	aad = append(aad, workspaceID[:]...)
	return binary.BigEndian.AppendUint32(aad, version)
}

func (k Key) WrapDataKey(workspaceID uuid.UUID, d DataKey) ([]byte, error) {
	return k.seal(purposeWorkspaceDataKey, dataKeyAAD(workspaceID, d.version), d.material)
}

func (k Key) UnwrapDataKey(workspaceID uuid.UUID, version uint32, wrapped []byte) (DataKey, error) {
	material, err := k.open(purposeWorkspaceDataKey, dataKeyAAD(workspaceID, version), wrapped)
	if err != nil {
		return DataKey{}, err
	}
	return DataKey{version: version, material: material}, nil
}

func (d DataKey) Seal(purpose string, id pgtype.UUID, plain []byte) ([]byte, error) {
	body, err := d.material.seal(purpose, id.Bytes[:], plain)
	if err != nil {
		return nil, err
	}
	var header [headerLen]byte
	copy(header[:], headerMagic[:])
	binary.BigEndian.PutUint32(header[versionAt:], d.version)
	return append(header[:], body...), nil
}

func (d DataKey) Open(purpose string, id pgtype.UUID, sealed []byte) ([]byte, error) {
	if _, ok := VersionOf(sealed); !ok {
		return nil, ErrUnreadable
	}
	return d.material.open(purpose, id.Bytes[:], sealed[headerLen:])
}

func VersionOf(sealed []byte) (uint32, bool) {
	if len(sealed) < headerLen || !bytes.Equal(sealed[:versionAt], headerMagic[:]) {
		return 0, false
	}
	version := binary.BigEndian.Uint32(sealed[versionAt:headerLen])
	if version == 0 || version > maxVersion {
		return 0, false
	}
	return version, true
}
