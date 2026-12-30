package pairing

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"regexp"
	"strconv"
)

// proofLabel keeps a proof from being mistaken for anything else that is
// ever made with the same secret.
const proofLabel = "javert-identity-v1"

// challengePattern has no line break in it, so the parts of the message that
// is proven cannot run into each other.
var challengePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{22,128}$`)

// ValidChallenge reports whether a challenge is long enough, and made of the
// characters of unpadded base64url.
func ValidChallenge(challenge string) bool {
	return challengePattern.MatchString(challenge)
}

// Proof returns what only a program that knows the secret can work out: the
// HMAC-SHA256, in unpadded base64url, of the label, the port and the
// challenge, joined by line feeds. The key is the 32 bytes that secret stands
// for. The port is in it so that another program cannot pass on a challenge
// to the real service and use its answer.
func Proof(secret string, port int, challenge string) (proof string, err error) {
	var key []byte

	key, err = base64.RawURLEncoding.DecodeString(secret)
	if err != nil || len(key) != secretBytes {
		// The cause could quote part of the secret.
		err = NewErr(ErrBadSecret)
		goto end
	}
	proof = base64.RawURLEncoding.EncodeToString(sign(key, proofLabel+"\n"+strconv.Itoa(port)+"\n"+challenge))
end:
	return proof, err
}

func sign(key []byte, message string) []byte {
	mac := hmac.New(sha256.New, key)
	// A hash's Write never fails.
	_, err := mac.Write([]byte(message))
	if err != nil {
		panic(err)
	}
	return mac.Sum(nil)
}

// CheckProof reports whether proof is the right one.
func CheckProof(secret string, port int, challenge, proof string) bool {
	want, err := Proof(secret, port, challenge)
	return err == nil && hmac.Equal([]byte(want), []byte(proof))
}
