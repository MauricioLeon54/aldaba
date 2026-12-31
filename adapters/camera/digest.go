package camera

import (
	"crypto/md5"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"regexp"
	"slices"
	"strings"

	"github.com/MauricioLeon54/aldaba/adapter"
)

var parameterPattern = regexp.MustCompile(`([A-Za-z]+)=(?:"((?:[^"\\]|\\.)*)"|([^\s,"]+))`)

// authorize answers a camera's challenge: Digest (RFC 7616) when it offers it, which never sends the password,
// and Basic only when it offers nothing else.
func authorize(challenges []string, credentials adapter.Credentials, requestURI string) (string, error) {
	if strings.ContainsAny(credentials.Username, ":\"\\\r\n") {
		return "", errors.New("the user name has a character that cameras do not take")
	}
	offersBasic := false
	for _, challenge := range challenges {
		scheme, rest, _ := strings.Cut(strings.TrimSpace(challenge), " ")
		switch strings.ToLower(scheme) {
		case "digest":
			if answer, isSupported := answerDigest(readParameters(rest), credentials, requestURI, rand.Text()); isSupported {
				return answer, nil
			}
		case "basic":
			offersBasic = true
		}
	}
	if offersBasic {
		return "Basic " + base64.StdEncoding.EncodeToString([]byte(credentials.Username+":"+credentials.Password)), nil
	}
	return "", errors.New("the camera asks for a kind of login the box does not know")
}

func readParameters(text string) map[string]string {
	parameters := map[string]string{}
	for _, match := range parameterPattern.FindAllStringSubmatch(text, -1) {
		parameters[strings.ToLower(match[1])] = match[2] + match[3]
	}
	return parameters
}

func answerDigest(challenge map[string]string, credentials adapter.Credentials, requestURI string, clientNonce string) (string, bool) {
	newHash := map[string]func() hash.Hash{"": md5.New, "MD5": md5.New, "SHA-256": sha256.New}[strings.ToUpper(challenge["algorithm"])]
	qops := strings.FieldsFunc(challenge["qop"], func(character rune) bool { return character == ',' || character == ' ' })
	if newHash == nil || challenge["nonce"] == "" || (len(qops) > 0 && !slices.Contains(qops, "auth")) {
		return "", false
	}
	digest := func(parts ...string) string {
		sum := newHash()
		sum.Write([]byte(strings.Join(parts, ":")))
		return hex.EncodeToString(sum.Sum(nil))
	}
	user, resource := digest(credentials.Username, challenge["realm"], credentials.Password), digest("GET", requestURI)
	const count = "00000001"
	response := digest(user, challenge["nonce"], resource)
	if len(qops) > 0 {
		response = digest(user, challenge["nonce"], count, clientNonce, "auth", resource)
	}
	answer := fmt.Sprintf(`Digest username="%s", realm="%s", nonce="%s", uri="%s", response="%s"`, credentials.Username, challenge["realm"], challenge["nonce"], requestURI, response)
	if challenge["algorithm"] != "" {
		answer += ", algorithm=" + challenge["algorithm"]
	}
	if challenge["opaque"] != "" {
		answer += fmt.Sprintf(`, opaque="%s"`, challenge["opaque"])
	}
	if len(qops) > 0 {
		answer += fmt.Sprintf(`, qop=auth, nc=%s, cnonce="%s"`, count, clientNonce)
	}
	return answer, true
}
