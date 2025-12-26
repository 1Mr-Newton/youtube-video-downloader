package stream

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/google/uuid"
)

const (
	streamLifespan = 30 * 60 // 30 minutes in seconds
)

var (
	streamCache = &sync.Map{}
	hmacSecret  []byte
)

func init() {
	// Generate HMAC secret
	hmacSecret = make([]byte, 32)
	rand.Read(hmacSecret)
}

// StreamData contains the stream information
type StreamData struct {
	Type         string            `json:"type"` // proxy, merge, audio, remux, mute, gif
	URLs         interface{}       `json:"urls"` // string or []string
	Service      string            `json:"service"`
	Filename     string            `json:"filename"`
	AudioFormat  string            `json:"audioFormat,omitempty"`
	AudioBitrate string            `json:"audioBitrate,omitempty"`
	AudioCopy    bool              `json:"audioCopy,omitempty"`
	Metadata     map[string]string `json:"metadata,omitempty"`
	IsHLS        bool              `json:"isHLS,omitempty"`
	Range        string            `json:"-"` // Set at request time
	Status       int               `json:"-"` // Error status
}

// CreateStream creates an encrypted stream URL
func CreateStream(data StreamData) (string, error) {
	// Generate IDs and secrets
	streamID := generateNanoID()
	iv := make([]byte, 16)
	rand.Read(iv)
	secret := make([]byte, 32)
	rand.Read(secret)

	exp := time.Now().Unix() + streamLifespan

	// Create HMAC signature
	sigData := fmt.Sprintf("%s,%d,%s,%s",
		streamID,
		exp,
		base64.URLEncoding.EncodeToString(iv),
		base64.URLEncoding.EncodeToString(secret),
	)
	sig := hashHmac(sigData)

	// Encrypt stream data
	encrypted, err := encryptStream(data, iv, secret)
	if err != nil {
		return "", err
	}

	// Store in cache
	streamCache.Store(streamID, encrypted)

	// Schedule cleanup
	go func() {
		time.Sleep(time.Duration(streamLifespan) * time.Second)
		streamCache.Delete(streamID)
	}()

	// Build URL
	apiURL := os.Getenv("API_URL")
	if apiURL == "" {
		apiURL = "http://localhost:9000"
	}

	tunnelURL := fmt.Sprintf("%s/tunnel?id=%s&exp=%d&sig=%s&sec=%s&iv=%s",
		apiURL,
		streamID,
		exp,
		base64.URLEncoding.EncodeToString(sig),
		base64.URLEncoding.EncodeToString(secret),
		base64.URLEncoding.EncodeToString(iv),
	)

	return tunnelURL, nil
}

// VerifyStream verifies and decrypts stream data
func VerifyStream(id, sig, exp, sec, iv string) (*StreamData, error) {
	// Verify expiration
	expTime, err := strconv.ParseInt(exp, 10, 64)
	if err != nil || expTime <= time.Now().Unix() {
		return &StreamData{Status: 404}, fmt.Errorf("expired")
	}

	// Decode parameters
	sigBytes, _ := base64.URLEncoding.DecodeString(sig)
	secBytes, _ := base64.URLEncoding.DecodeString(sec)
	ivBytes, _ := base64.URLEncoding.DecodeString(iv)

	// Verify HMAC
	sigData := fmt.Sprintf("%s,%d,%s,%s", id, expTime, iv, sec)
	expectedSig := hashHmac(sigData)
	if !hmac.Equal(sigBytes, expectedSig) {
		return &StreamData{Status: 401}, fmt.Errorf("invalid signature")
	}

	// Get encrypted data from cache
	encrypted, ok := streamCache.Load(id)
	if !ok {
		return &StreamData{Status: 404}, fmt.Errorf("not found")
	}

	// Decrypt
	data, err := decryptStream(encrypted.([]byte), ivBytes, secBytes)
	if err != nil {
		return &StreamData{Status: 500}, err
	}

	return data, nil
}

func generateNanoID() string {
	id := uuid.New().String()
	// Return first 21 chars like nanoid
	return id[:21]
}

func hashHmac(data string) []byte {
	h := hmac.New(sha256.New, hmacSecret)
	h.Write([]byte(data))
	return h.Sum(nil)
}

func encryptStream(data StreamData, iv, secret []byte) ([]byte, error) {
	plaintext, err := json.Marshal(data)
	if err != nil {
		return nil, err
	}

	block, err := aes.NewCipher(secret)
	if err != nil {
		return nil, err
	}

	// Pad plaintext to block size
	padding := aes.BlockSize - len(plaintext)%aes.BlockSize
	padtext := make([]byte, len(plaintext)+padding)
	copy(padtext, plaintext)
	for i := len(plaintext); i < len(padtext); i++ {
		padtext[i] = byte(padding)
	}

	ciphertext := make([]byte, len(padtext))
	mode := cipher.NewCBCEncrypter(block, iv)
	mode.CryptBlocks(ciphertext, padtext)

	return ciphertext, nil
}

func decryptStream(ciphertext, iv, secret []byte) (*StreamData, error) {
	block, err := aes.NewCipher(secret)
	if err != nil {
		return nil, err
	}

	if len(ciphertext) < aes.BlockSize || len(ciphertext)%aes.BlockSize != 0 {
		return nil, fmt.Errorf("invalid ciphertext")
	}

	plaintext := make([]byte, len(ciphertext))
	mode := cipher.NewCBCDecrypter(block, iv)
	mode.CryptBlocks(plaintext, ciphertext)

	// Remove padding
	padding := int(plaintext[len(plaintext)-1])
	if padding > aes.BlockSize || padding == 0 {
		return nil, fmt.Errorf("invalid padding")
	}
	plaintext = plaintext[:len(plaintext)-padding]

	var data StreamData
	if err := json.Unmarshal(plaintext, &data); err != nil {
		return nil, err
	}

	return &data, nil
}

