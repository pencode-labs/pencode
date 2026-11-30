// Package secrets encrypts persisted remote connection credentials.
package secrets

import (
	"crypto/aes"
	"crypto/cipher"
)

const KeySize = 32

func NewCipher(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}
