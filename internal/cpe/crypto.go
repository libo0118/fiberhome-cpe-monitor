package cpe

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

//go:embed rsa_key.b64
var embeddedRSAB64 string

var aesIV = []byte("opqrstuvwxyz{|}~")

type Crypto struct {
	priv *rsa.PrivateKey
}

func NewCrypto() (*Crypto, error) {
	clean := strings.Map(func(r rune) rune {
		if r == '\r' || r == '\n' || r == ' ' || r == '\t' {
			return -1
		}
		return r
	}, embeddedRSAB64)
	der, err := base64.StdEncoding.DecodeString(clean)
	if err != nil {
		return nil, fmt.Errorf("decode embedded rsa key: %w", err)
	}
	if pk, err := x509.ParsePKCS1PrivateKey(der); err == nil {
		return &Crypto{priv: pk}, nil
	}
	anyKey, err := x509.ParsePKCS8PrivateKey(der)
	if err != nil {
		return nil, fmt.Errorf("parse rsa private key: %w", err)
	}
	pk, ok := anyKey.(*rsa.PrivateKey)
	if !ok {
		return nil, errors.New("embedded key is not RSA")
	}
	return &Crypto{priv: pk}, nil
}

// EncryptHelper encrypts a 5-char AES key helper with the embedded RSA public key (for tests).
func (c *Crypto) EncryptHelper(helper string) (string, error) {
	ct, err := rsa.EncryptPKCS1v15(rand.Reader, &c.priv.PublicKey, []byte(helper))
	if err != nil {
		return "", fmt.Errorf("rsa encrypt helper: %w", err)
	}
	return "6zl0qn" + base64.StdEncoding.EncodeToString(ct), nil
}

// DecryptHelper decrypts the dynamic 5-char AES key helper from is_encrypt.
func (c *Crypto) DecryptHelper(rawData string) (string, error) {
	rawData = strings.TrimSpace(rawData)
	if len(rawData) <= 6 {
		return "", fmt.Errorf("is_encrypt payload too short (%d)", len(rawData))
	}
	ct, err := base64.StdEncoding.DecodeString(rawData[6:])
	if err != nil {
		return "", fmt.Errorf("base64 decode is_encrypt: %w", err)
	}
	pt, err := rsa.DecryptPKCS1v15(rand.Reader, c.priv, ct)
	if err != nil {
		return "", fmt.Errorf("rsa decrypt is_encrypt: %w", err)
	}
	helper := strings.TrimSpace(string(pt))
	if len(helper) < 5 {
		return "", fmt.Errorf("decrypted helper too short: %q", helper)
	}
	return helper, nil
}

// DeriveAESKey implements FiberHome _0x46c520_ sessionid + helper -> 16-byte AES key.
func DeriveAESKey(sessionID, helper string) ([]byte, error) {
	if len(sessionID) < 16 {
		return nil, fmt.Errorf("sessionid too short (%d)", len(sessionID))
	}
	if len(helper) < 5 {
		return nil, fmt.Errorf("helper too short (%d)", len(helper))
	}
	shift := int(sessionID[1])%3 - 1
	out := make([]byte, 16)
	hi := 0
	n := len(sessionID)
	for i := 0; i < 16; i++ {
		switch i {
		case 5, 7, 10, 11, 13:
			out[i] = byte(int(helper[hi]) + shift)
			hi++
		default:
			if n > i*4+2 {
				out[i] = byte(int(sessionID[n-2-i*4]) - 1)
			} else {
				idx := i*4 - 31
				if idx < 0 || idx >= n {
					return nil, fmt.Errorf("sessionid index out of range: %d (len %d)", idx, n)
				}
				out[i] = byte(int(sessionID[idx]) + 1)
			}
		}
	}
	return out, nil
}

func pkcs7Pad(data []byte, blockSize int) []byte {
	padLen := blockSize - (len(data) % blockSize)
	return append(data, bytes.Repeat([]byte{byte(padLen)}, padLen)...)
}

func pkcs7Unpad(data []byte, blockSize int) ([]byte, error) {
	if len(data) == 0 || len(data)%blockSize != 0 {
		return nil, errors.New("invalid padded length")
	}
	padLen := int(data[len(data)-1])
	if padLen == 0 || padLen > blockSize || padLen > len(data) {
		return nil, errors.New("invalid padding byte")
	}
	for i := len(data) - padLen; i < len(data); i++ {
		if int(data[i]) != padLen {
			return nil, errors.New("corrupted padding")
		}
	}
	return data[:len(data)-padLen], nil
}

func EncryptPayload(plaintext, sessionID, helper string) (string, error) {
	key, err := DeriveAESKey(sessionID, helper)
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	padded := pkcs7Pad([]byte(plaintext), aes.BlockSize)
	ct := make([]byte, len(padded))
	cipher.NewCBCEncrypter(block, aesIV).CryptBlocks(ct, padded)
	return "6zl0qn" + hex.EncodeToString(ct), nil
}

func DecryptPayload(respText, sessionID, helper string) (string, error) {
	respText = strings.TrimSpace(respText)
	if respText == "" {
		return "", nil
	}
	if strings.HasPrefix(respText, "{") || strings.HasPrefix(respText, "[") {
		return respText, nil
	}
	if len(respText) <= 6 {
		return "", fmt.Errorf("encrypted response too short: %q", respText)
	}
	ct, err := hex.DecodeString(respText[6:])
	if err != nil {
		return "", fmt.Errorf("hex decode response: %w", err)
	}
	key, err := DeriveAESKey(sessionID, helper)
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	if len(ct)%aes.BlockSize != 0 {
		return "", fmt.Errorf("ciphertext not multiple of block size (%d)", len(ct))
	}
	pt := make([]byte, len(ct))
	cipher.NewCBCDecrypter(block, aesIV).CryptBlocks(pt, ct)
	unpadded, err := pkcs7Unpad(pt, aes.BlockSize)
	if err != nil {
		return "", err
	}
	return string(unpadded), nil
}
