package signing

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"github.com/microvm-registry/microvm-registry/internal/manifest"
)

const ProvenancePayloadType = "application/vnd.in-toto+json"

// Signer permits external signing integrations without storing private keys in artifacts.
type Signer interface {
	KeyID() string
	Sign(context.Context, []byte) ([]byte, error)
}
type LocalSigner struct{ Key KeyFile }

func (s LocalSigner) KeyID() string { return s.Key.KeyID }
func (s LocalSigner) Sign(_ context.Context, payload []byte) ([]byte, error) {
	_, priv, err := decodeKey(s.Key)
	if err != nil {
		return nil, err
	}
	return ed25519.Sign(priv, payload), nil
}
func SignPayload(ctx context.Context, typ string, payload []byte, s Signer) (Envelope, error) {
	sig, err := s.Sign(ctx, PAE(typ, payload))
	if err != nil {
		return Envelope{}, err
	}
	return Envelope{PayloadType: typ, Payload: base64.StdEncoding.EncodeToString(payload), Signatures: []Signature{{KeyID: s.KeyID(), Sig: base64.StdEncoding.EncodeToString(sig)}}}, nil
}
func VerifyPayload(e Envelope, typ string, keys map[string]ed25519.PublicKey) ([]byte, string, error) {
	if e.PayloadType != typ {
		return nil, "", errors.New("unexpected signed payload type")
	}
	payload, err := base64.StdEncoding.DecodeString(e.Payload)
	if err != nil {
		return nil, "", err
	}
	for _, sig := range e.Signatures {
		pub, ok := keys[sig.KeyID]
		b, err := base64.StdEncoding.DecodeString(sig.Sig)
		if ok && err == nil && KeyID(pub) == sig.KeyID && ed25519.Verify(pub, PAE(typ, payload), b) {
			return payload, sig.KeyID, nil
		}
	}
	return nil, "", errors.New("no valid trusted signature")
}

type Statement struct {
	Type          string          `json:"_type"`
	Subject       []Subject       `json:"subject"`
	PredicateType string          `json:"predicateType"`
	Predicate     json.RawMessage `json:"predicate"`
}
type Subject struct {
	Name   string            `json:"name"`
	Digest map[string]string `json:"digest"`
}

func ValidateStatement(payload []byte, digest string) error {
	var stmt Statement
	if err := json.Unmarshal(payload, &stmt); err != nil {
		return err
	}
	if stmt.Type != "https://in-toto.io/Statement/v1" || stmt.PredicateType == "" || len(stmt.Predicate) == 0 {
		return errors.New("in-toto v1 statement and predicate required")
	}
	for _, subject := range stmt.Subject {
		if "sha256:"+subject.Digest["sha256"] == digest {
			return nil
		}
	}
	return errors.New("attestation subject does not match the immutable manifest digest")
}
func ManifestDigest(m manifest.Manifest) (string, error) {
	b, err := m.CanonicalJSON()
	if err != nil {
		return "", err
	}
	return manifest.DigestBytes(b), nil
}
