package signing

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/microvm-registry/microvm-registry/internal/manifest"
)

const PayloadType = "application/vnd.microvm.artifact.manifest.v1+json"

type Envelope struct {
	PayloadType string      `json:"payloadType"`
	Payload     string      `json:"payload"`
	Signatures  []Signature `json:"signatures"`
}
type Signature struct {
	KeyID string `json:"keyid"`
	Sig   string `json:"sig"`
}
type KeyFile struct {
	KeyType    string `json:"key_type"`
	KeyID      string `json:"key_id"`
	PublicKey  string `json:"public_key"`
	PrivateKey string `json:"private_key"`
}
type Verification struct {
	Verified bool   `json:"verified"`
	KeyID    string `json:"key_id,omitempty"`
	Trusted  bool   `json:"trusted"`
	Message  string `json:"message"`
}

func KeyID(public ed25519.PublicKey) string {
	sum := sha256.Sum256(public)
	return hex.EncodeToString(sum[:])
}

func GenerateKey() (KeyFile, error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return KeyFile{}, err
	}
	return KeyFile{KeyType: "ed25519", KeyID: KeyID(pub), PublicKey: base64.StdEncoding.EncodeToString(pub), PrivateKey: base64.StdEncoding.EncodeToString(priv)}, nil
}

func SaveKey(path string, k KeyFile) error {
	if _, _, err := decodeKey(k); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(k, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, writeErr := f.Write(data)
	syncErr := f.Sync()
	closeErr := f.Close()
	if writeErr != nil {
		os.Remove(path)
		return writeErr
	}
	if syncErr != nil {
		return syncErr
	}
	return closeErr
}

func LoadKey(path string) (KeyFile, error) {
	info, err := os.Stat(path)
	if err != nil {
		return KeyFile{}, err
	}
	if info.Mode().Perm()&0o077 != 0 {
		return KeyFile{}, errors.New("private key file permissions must not allow group or other access")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return KeyFile{}, err
	}
	var k KeyFile
	if err := json.Unmarshal(data, &k); err != nil {
		return k, err
	}
	_, _, err = decodeKey(k)
	return k, err
}

func LoadPublic(path string) (ed25519.PublicKey, string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, "", err
	}
	var key KeyFile
	if err := json.Unmarshal(data, &key); err != nil {
		return nil, "", err
	}
	if key.KeyType != "ed25519" {
		return nil, "", errors.New("unsupported public key type")
	}
	public, err := base64.StdEncoding.DecodeString(key.PublicKey)
	if err != nil || len(public) != ed25519.PublicKeySize {
		return nil, "", errors.New("invalid Ed25519 public key")
	}
	id := KeyID(ed25519.PublicKey(public))
	if key.KeyID != "" && key.KeyID != id {
		return nil, "", errors.New("public key ID mismatch")
	}
	return ed25519.PublicKey(public), id, nil
}

func Sign(m manifest.Manifest, k KeyFile) (Envelope, error) {
	if err := m.Validate(); err != nil {
		return Envelope{}, err
	}
	pub, priv, err := decodeKey(k)
	if err != nil {
		return Envelope{}, err
	}
	payload, err := m.CanonicalJSON()
	if err != nil {
		return Envelope{}, err
	}
	sig := ed25519.Sign(priv, PAE(PayloadType, payload))
	return Envelope{PayloadType: PayloadType, Payload: base64.StdEncoding.EncodeToString(payload), Signatures: []Signature{{KeyID: KeyID(pub), Sig: base64.StdEncoding.EncodeToString(sig)}}}, nil
}

func Verify(m manifest.Manifest, e Envelope, trusted map[string]ed25519.PublicKey) Verification {
	canonical, err := m.CanonicalJSON()
	if err != nil {
		return Verification{Message: "manifest canonicalization failed"}
	}
	if e.PayloadType != PayloadType {
		return Verification{Message: "unexpected DSSE payload type"}
	}
	payload, err := base64.StdEncoding.DecodeString(e.Payload)
	if err != nil || string(payload) != string(canonical) {
		return Verification{Message: "signed payload does not match the published manifest"}
	}
	for _, sig := range e.Signatures {
		pub, ok := trusted[sig.KeyID]
		if !ok {
			continue
		}
		encoded, err := base64.StdEncoding.DecodeString(sig.Sig)
		if err != nil || len(encoded) != ed25519.SignatureSize {
			continue
		}
		if KeyID(pub) != sig.KeyID || !ed25519.Verify(pub, PAE(e.PayloadType, payload), encoded) {
			continue
		}
		return Verification{Verified: true, KeyID: sig.KeyID, Trusted: true, Message: "signature is valid for the trusted publisher key"}
	}
	if len(e.Signatures) == 0 {
		return Verification{Message: "no signatures in envelope"}
	}
	return Verification{Message: "no signature verified with a configured trusted publisher key"}
}

func PAE(payloadType string, payload []byte) []byte {
	return []byte(fmt.Sprintf("DSSEv1 %d %s %d ", len(payloadType), payloadType, len(payload)) + string(payload))
}

func decodeKey(k KeyFile) (ed25519.PublicKey, ed25519.PrivateKey, error) {
	if k.KeyType != "ed25519" {
		return nil, nil, errors.New("unsupported signing key type")
	}
	pub, err := base64.StdEncoding.DecodeString(k.PublicKey)
	if err != nil || len(pub) != ed25519.PublicKeySize {
		return nil, nil, errors.New("invalid Ed25519 public key")
	}
	priv, err := base64.StdEncoding.DecodeString(k.PrivateKey)
	if err != nil || len(priv) != ed25519.PrivateKeySize {
		return nil, nil, errors.New("invalid Ed25519 private key")
	}
	if !strings.EqualFold(KeyID(pub), k.KeyID) || !ed25519.PublicKey(priv[32:]).Equal(ed25519.PublicKey(pub)) {
		return nil, nil, errors.New("signing key public/private material does not match its key ID")
	}
	return ed25519.PublicKey(pub), ed25519.PrivateKey(priv), nil
}
