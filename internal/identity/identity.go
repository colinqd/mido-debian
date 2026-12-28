// Package identity manages a device's long-term signing and HPKE keys.
package identity

import (
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/hpke"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const (
	IdentityVersion = 1
	identityFile    = "device-identity.json"
	maxIdentitySize = 4096
)

var (
	ErrIdentityExists = errors.New("device identity already exists")
	ErrInvalidBundle  = errors.New("invalid device public-key bundle")
)

type PublicBundle struct {
	Version          int    `json:"version"`
	DeviceID         string `json:"device_id"`
	SigningKeyID     string `json:"signing_key_id"`
	HPKEKeyID        string `json:"hpke_key_id"`
	SigningPublicKey string `json:"signing_public_key"`
	HPKEPublicKey    string `json:"hpke_public_key"`
}

type diskIdentity struct {
	Version           int    `json:"version"`
	SigningPrivateKey string `json:"signing_private_key"`
	HPKEPrivateKey    string `json:"hpke_private_key"`
}

type Identity struct {
	signingPrivate ed25519.PrivateKey
	hpkePrivate    hpke.PrivateKey
	bundle         PublicBundle
}

func Generate() (*Identity, error) {
	signingPublic, signingPrivate, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("generate Ed25519 identity key: %w", err)
	}
	kem := hpke.DHKEM(ecdh.X25519())
	hpkePrivate, err := kem.GenerateKey()
	if err != nil {
		return nil, fmt.Errorf("generate X25519 HPKE key: %w", err)
	}
	return fromPrivateKeys(signingPrivate, hpkePrivate, signingPublic, hpkePrivate.PublicKey().Bytes())
}

func LoadOrCreate(stateDir string) (*Identity, error) {
	path, err := identityPath(stateDir, true)
	if err != nil {
		return nil, err
	}
	identity, err := Load(stateDir)
	if err == nil {
		return identity, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}

	identity, err = Generate()
	if err != nil {
		return nil, err
	}
	if err := identity.Save(stateDir); err != nil {
		if errors.Is(err, ErrIdentityExists) {
			return Load(stateDir)
		}
		return nil, err
	}
	_ = path
	return identity, nil
}

func Load(stateDir string) (*Identity, error) {
	path, err := identityPath(stateDir, false)
	if err != nil {
		return nil, err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return nil, errors.New("device identity must be a private regular file")
	}
	if info.Size() > maxIdentitySize {
		return nil, errors.New("device identity file exceeds size limit")
	}

	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open device identity: %w", err)
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxIdentitySize+1))
	if err != nil {
		return nil, fmt.Errorf("read device identity: %w", err)
	}
	if len(data) > maxIdentitySize {
		return nil, errors.New("device identity file exceeds size limit")
	}

	decoder := json.NewDecoder(strings.NewReader(string(data)))
	decoder.DisallowUnknownFields()
	var stored diskIdentity
	if err := decoder.Decode(&stored); err != nil {
		return nil, fmt.Errorf("decode device identity: %w", err)
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return nil, errors.New("device identity contains multiple JSON values")
		}
		return nil, fmt.Errorf("read device identity trailer: %w", err)
	}
	if stored.Version != IdentityVersion {
		return nil, fmt.Errorf("unsupported device identity version %d", stored.Version)
	}

	signingPrivate, err := base64.RawURLEncoding.DecodeString(stored.SigningPrivateKey)
	if err != nil || len(signingPrivate) != ed25519.PrivateKeySize {
		return nil, errors.New("stored Ed25519 private key is invalid")
	}
	hpkePrivateBytes, err := base64.RawURLEncoding.DecodeString(stored.HPKEPrivateKey)
	if err != nil || len(hpkePrivateBytes) != 32 {
		return nil, errors.New("stored X25519 private key is invalid")
	}
	kem := hpke.DHKEM(ecdh.X25519())
	hpkePrivate, err := kem.NewPrivateKey(hpkePrivateBytes)
	if err != nil {
		return nil, errors.New("stored X25519 private key cannot be decoded")
	}
	return fromPrivateKeys(
		ed25519.PrivateKey(signingPrivate),
		hpkePrivate,
		ed25519.PrivateKey(signingPrivate).Public().(ed25519.PublicKey),
		hpkePrivate.PublicKey().Bytes(),
	)
}

func (i *Identity) Save(stateDir string) error {
	if i == nil || len(i.signingPrivate) != ed25519.PrivateKeySize || i.hpkePrivate == nil {
		return errors.New("device identity is not initialized")
	}
	path, err := identityPath(stateDir, true)
	if err != nil {
		return err
	}
	hpkeBytes, err := i.hpkePrivate.Bytes()
	if err != nil {
		return errors.New("serialize X25519 private key failed")
	}
	data, err := json.Marshal(diskIdentity{
		Version:           IdentityVersion,
		SigningPrivateKey: base64.RawURLEncoding.EncodeToString(i.signingPrivate),
		HPKEPrivateKey:    base64.RawURLEncoding.EncodeToString(hpkeBytes),
	})
	if err != nil {
		return fmt.Errorf("encode device identity: %w", err)
	}
	data = append(data, '\n')

	temp, err := os.CreateTemp(filepath.Dir(path), ".device-identity-*")
	if err != nil {
		return fmt.Errorf("create identity temporary file: %w", err)
	}
	tempPath := temp.Name()
	defer os.Remove(tempPath)

	if err := temp.Chmod(0600); err != nil {
		_ = temp.Close()
		return fmt.Errorf("secure identity temporary file: %w", err)
	}
	if _, err := temp.Write(data); err != nil {
		_ = temp.Close()
		return fmt.Errorf("write device identity: %w", err)
	}
	if err := temp.Sync(); err != nil {
		_ = temp.Close()
		return fmt.Errorf("sync device identity: %w", err)
	}
	if err := temp.Close(); err != nil {
		return fmt.Errorf("close device identity: %w", err)
	}
	if err := os.Link(tempPath, path); err != nil {
		if errors.Is(err, os.ErrExist) {
			return ErrIdentityExists
		}
		return fmt.Errorf("install device identity without overwrite: %w", err)
	}
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return fmt.Errorf("open identity directory: %w", err)
	}
	defer dir.Close()
	if err := dir.Sync(); err != nil {
		return fmt.Errorf("sync identity directory: %w", err)
	}
	return nil
}

func (i *Identity) PublicBundle() PublicBundle {
	if i == nil {
		return PublicBundle{}
	}
	return i.bundle
}

func (i *Identity) Sign(message []byte) []byte {
	if i == nil || len(i.signingPrivate) != ed25519.PrivateKeySize {
		return nil
	}
	return ed25519.Sign(i.signingPrivate, message)
}

func (i *Identity) NewHPKERecipient(enc, info []byte) (*hpke.Recipient, error) {
	if i == nil || i.hpkePrivate == nil {
		return nil, errors.New("device identity is not initialized")
	}
	return hpke.NewRecipient(enc, i.hpkePrivate, hpke.HKDFSHA256(), hpke.AES128GCM(), info)
}

func ValidatePublicBundle(bundle PublicBundle) error {
	if bundle.Version != IdentityVersion {
		return fmt.Errorf("%w: unsupported version", ErrInvalidBundle)
	}
	signingPublic, err := base64.RawURLEncoding.DecodeString(bundle.SigningPublicKey)
	if err != nil || len(signingPublic) != ed25519.PublicKeySize {
		return fmt.Errorf("%w: Ed25519 public key is malformed", ErrInvalidBundle)
	}
	hpkePublic, err := base64.RawURLEncoding.DecodeString(bundle.HPKEPublicKey)
	if err != nil || len(hpkePublic) != 32 {
		return fmt.Errorf("%w: X25519 public key is malformed", ErrInvalidBundle)
	}
	kem := hpke.DHKEM(ecdh.X25519())
	if _, err := kem.NewPublicKey(hpkePublic); err != nil {
		return fmt.Errorf("%w: X25519 public key is invalid", ErrInvalidBundle)
	}
	if bundle.SigningKeyID != keyID(signingPublic) || bundle.HPKEKeyID != keyID(hpkePublic) {
		return fmt.Errorf("%w: key fingerprint mismatch", ErrInvalidBundle)
	}
	if bundle.DeviceID != deviceID(signingPublic, hpkePublic) {
		return fmt.Errorf("%w: device ID does not match public keys", ErrInvalidBundle)
	}
	return nil
}

func VerifySignature(bundle PublicBundle, message, signature []byte) bool {
	if ValidatePublicBundle(bundle) != nil {
		return false
	}
	public, _ := base64.RawURLEncoding.DecodeString(bundle.SigningPublicKey)
	return ed25519.Verify(ed25519.PublicKey(public), message, signature)
}

func fromPrivateKeys(signingPrivate ed25519.PrivateKey, hpkePrivate hpke.PrivateKey, signingPublic, hpkePublic []byte) (*Identity, error) {
	if len(signingPrivate) != ed25519.PrivateKeySize || len(signingPublic) != ed25519.PublicKeySize || hpkePrivate == nil || len(hpkePublic) != 32 {
		return nil, errors.New("generated identity key has invalid length")
	}
	bundle := PublicBundle{
		Version:          IdentityVersion,
		DeviceID:         deviceID(signingPublic, hpkePublic),
		SigningKeyID:     keyID(signingPublic),
		HPKEKeyID:        keyID(hpkePublic),
		SigningPublicKey: base64.RawURLEncoding.EncodeToString(signingPublic),
		HPKEPublicKey:    base64.RawURLEncoding.EncodeToString(hpkePublic),
	}
	if err := ValidatePublicBundle(bundle); err != nil {
		return nil, err
	}
	return &Identity{
		signingPrivate: append(ed25519.PrivateKey(nil), signingPrivate...),
		hpkePrivate:    hpkePrivate,
		bundle:         bundle,
	}, nil
}

func identityPath(stateDir string, createDir bool) (string, error) {
	if !filepath.IsAbs(stateDir) {
		return "", errors.New("identity state directory must be an absolute path")
	}
	if createDir {
		if err := os.MkdirAll(stateDir, 0700); err != nil {
			return "", fmt.Errorf("create identity state directory: %w", err)
		}
	}
	info, err := os.Lstat(stateDir)
	if err != nil {
		return "", fmt.Errorf("inspect identity state directory: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return "", errors.New("identity state path must be a real directory, not a symlink")
	}
	if createDir {
		if err := os.Chmod(stateDir, 0700); err != nil {
			return "", fmt.Errorf("secure identity state directory: %w", err)
		}
	}
	return filepath.Join(stateDir, identityFile), nil
}

func keyID(public []byte) string {
	digest := sha256.Sum256(public)
	return hex.EncodeToString(digest[:])
}

func deviceID(signingPublic, hpkePublic []byte) string {
	hash := sha256.New()
	_, _ = hash.Write([]byte("mido-ercp-device-id-v1\x00"))
	_, _ = hash.Write(signingPublic)
	_, _ = hash.Write(hpkePublic)
	encoded := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(hash.Sum(nil))
	return "mido1-" + strings.ToLower(encoded)
}
