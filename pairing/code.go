package pairing

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"strconv"
	"strings"
	"time"
)

const (
	// letters are the 31 that nobody mistakes for another: no I, L or 1, and
	// no O or 0.
	letters    = "ABCDEFGHJKMNPQRSTUVWXYZ23456789"
	codeLength = 9
	groupSize  = 3

	secretBytes = 32
	idLength    = 16
)

// How long codes are good for.
const (
	CodeLife    = 10 * time.Minute
	GUICodeLife = time.Minute
)

// Code is a one-time code, as shown to the user.
type Code struct {
	// Text is the place of the service's port in its list, counting from 1,
	// and then the secret part: 3-K7Q-F9M-2PX.
	Text    string
	Expires time.Time
}

// newText returns a new code for the service on the port at place. Its secret
// part has 31^9 possible values, over 44 bits.
func newText(place int) string {
	var text strings.Builder

	text.WriteString(strconv.Itoa(place))
	for i := range codeLength {
		if i%groupSize == 0 {
			text.WriteByte('-')
		}
		text.WriteByte(letters[randomBelow(len(letters))])
	}
	return text.String()
}

// randomBelow returns an unbiased random number from 0 to n-1, for n up to 256.
func randomBelow(n int) int {
	var b [1]byte

	limit := 256 - 256%n
	for {
		// It never fails; see crypto/rand.
		_, err := rand.Read(b[:])
		if err == nil && int(b[0]) < limit {
			break
		}
	}
	return int(b[0]) % n
}

// hashCode hashes a code however it was typed: in any case, and with or
// without its dashes. The first dash counts, as it ends the place.
func hashCode(text string) string {
	text = strings.ToUpper(strings.Join(strings.Fields(text), ""))
	place, rest, _ := strings.Cut(text, "-")
	return hash(place + "-" + strings.ReplaceAll(rest, "-", ""))
}

func hash(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

// newSecret returns 32 random bytes as text that is safe in a header.
func newSecret() string {
	b := make([]byte, secretBytes)
	// It never fails; see crypto/rand.
	_, err := rand.Read(b)
	if err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

func newID() string {
	return strings.ToLower(rand.Text()[:idLength])
}
