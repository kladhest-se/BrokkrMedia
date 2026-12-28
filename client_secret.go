package main

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
)

// Access is serialized by the dashboard mutex. The wrapping key stays in
// local service state, separate from credentials and shared media.
func clientCipher(create bool) (cipher.AEAD, error) {
	path := filepath.Join(os.Getenv("BROKKR_STATE"), "client-secrets.key")
	key, err := os.ReadFile(path)
	if create && os.IsNotExist(err) {
		key = make([]byte, 32)
		rand.Read(key)
		err = save(path, key)
	}
	if err != nil {
		return nil, err
	}
	if len(key) != 32 {
		return nil, errors.New("invalid client encryption key")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

func (p *clientProfile) sealSecret(id, secret string) error {
	a, err := clientCipher(true)
	if err != nil {
		return err
	}
	p.SealedSecret = a.Seal(nil, nil, []byte(secret), []byte(id))
	return nil
}

func (w *Worker) revealClientKey(id string) (string, error) {
	p := w.profile(id)
	if len(p.SealedSecret) == 0 {
		return "", errors.New("This older key cannot be shown. Rotate it to create a new key.")
	}
	a, err := clientCipher(false)
	if err != nil {
		return "", err
	}
	secret, err := a.Open(nil, nil, p.SealedSecret, []byte(id))
	if err != nil || sha256.Sum256(secret) != w.keys[id] {
		return "", errors.New("invalid saved secret")
	}
	cert, err := os.ReadFile("server.der")
	if err != nil || len(cert) == 0 {
		return "", errors.New("certificate unavailable")
	}
	return id + "." + base64.RawURLEncoding.EncodeToString(cert) + "." + string(secret), nil
}
