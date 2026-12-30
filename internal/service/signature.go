// Package service вычисляет и проверяет подписи тел HTTP-запросов и ответов.
package service

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
)

// GenSignature вычисляет HMAC-SHA256 для data с ключом key.
func GenSignature(data []byte, key string) []byte {
	h := hmac.New(sha256.New, []byte(key))
	h.Write(data)
	return h.Sum(nil)
}

// GenSignatureBase64 возвращает подпись в кодировке Base64 для заголовка HashSHA256.
func GenSignatureBase64(data []byte, key string) string {
	return base64.StdEncoding.EncodeToString(GenSignature(data, key))
}

// CheckSignature проверяет, совпадает ли hash с HMAC-SHA256 для data и key.
func CheckSignature(data []byte, key string, hash []byte) bool {
	return hmac.Equal(hash, GenSignature(data, key))
}

// CheckSignatureBase64 проверяет подпись из заголовка HashSHA256.
// При некорректной кодировке Base64 возвращает false.
func CheckSignatureBase64(data []byte, key string, signature string) bool {
	hash, err := base64.StdEncoding.DecodeString(signature)
	if err != nil {
		return false
	}
	return CheckSignature(data, key, hash)
}
