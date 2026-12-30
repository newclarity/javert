package pairing

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mikeschinkel/go-dt"

	"github.com/newclarity/javert/userstate"
)

const (
	wantProof = "ICFjXqhTaTxVjxQVOQUv24vJ4trA6xA-3ju_FI54HYI"

	chrome  = "chrome-extension://abcdefghijklmnopabcdefghijklmnop"
	firefox = "moz-extension://0d5b0b5e-1111-4222-8333-444455556666"
	gui     = "http://127.0.0.1:47811"
)

// testDesk is the service's desk. Its clock moves only by hand.
type testDesk struct {
	*Desk
	t      *testing.T
	folder *userstate.Folder
	clock  time.Time
}

func newTestDesk(t *testing.T) *testDesk {
	t.Helper()
	folder, err := userstate.Open(dt.DirPath(filepath.Join(t.TempDir(), "state")))
	if err != nil {
		t.Fatal(err)
	}
	d := &testDesk{Desk: NewDesk(folder, gui), t: t, folder: folder, clock: time.Now()}
	d.now = func() time.Time { return d.clock }
	return d
}

// code opens a code as `javert pair` does, in a program of its own.
func (d *testDesk) code() string {
	d.t.Helper()
	terminal := NewDesk(d.folder, "")
	terminal.now = d.now
	code, err := terminal.NewCode(3)
	if err != nil {
		d.t.Fatal(err)
	}
	return code.Text
}

func (d *testDesk) mustPair(code, origin string) Granted {
	d.t.Helper()
	g, err := d.Pair(code, "Browser", origin)
	if err != nil {
		d.t.Fatal(err)
	}
	return g
}

func (d *testDesk) works(token string) bool {
	d.t.Helper()
	_, ok, err := d.Authenticate(token)
	if err != nil {
		d.t.Fatal(err)
	}
	return ok
}

func (d *testDesk) wantRefused(code, origin string, reason error) {
	d.t.Helper()
	g, err := d.Pair(code, "Browser", origin)
	if !errors.Is(err, ErrRefused) || !errors.Is(err, reason) || g != (Granted{}) {
		d.t.Errorf("got %+v, %v; want %v", g, err, reason)
	}
}

func wrongCode(i int) string {
	return "3-AAA-AAA-AA" + strconv.Itoa(i+2)
}

func TestCodesAreEasyToType(t *testing.T) {
	pattern := regexp.MustCompile(`^3(-[A-HJKMNP-Z2-9]{3}){3}$`)
	d := newTestDesk(t)
	seen := map[string]bool{}
	for range 50 {
		code := d.code()
		if !pattern.MatchString(code) || seen[code] {
			t.Errorf("code %s", code)
		}
		seen[code] = true
	}
	for _, typed := range []func(code string) string{
		strings.ToLower,
		func(code string) string { return "  " + code + "\n" },
		func(code string) string { return code[:2] + strings.ReplaceAll(code[2:], "-", "") },
		func(code string) string { return code[:2] + strings.ReplaceAll(code[2:], "-", " ") },
	} {
		d.mustPair(typed(d.code()), chrome)
	}
	// The dash after the place is part of the code.
	if hashCode("31-AAAAAAAAA") == hashCode("3-1AAAAAAAAA") {
		t.Error("two codes hash alike")
	}
}

func TestCodeWorksOnce(t *testing.T) {
	d := newTestDesk(t)
	code := d.code()
	g := d.mustPair(code, chrome)
	if !d.works(g.Token) {
		t.Fatal("the token does not work")
	}
	d.wantRefused(code, chrome, ErrUnknownCode)
	if !d.works(g.Token) {
		t.Error("the token stopped working")
	}
}

func TestLostReplyCanBeAskedForAgain(t *testing.T) {
	d := newTestDesk(t)
	code := d.code()
	lost := d.mustPair(code, chrome)
	d.wantRefused(code, firefox, ErrOtherOrigin)
	g := d.mustPair(code, chrome)
	if d.works(lost.Token) || !d.works(g.Token) || g.ID != lost.ID || g.Secret == lost.Secret {
		t.Error("the second token must replace the first")
	}
	pairings, err := d.Pairings()
	if err != nil || len(pairings) != 1 || !pairings[0].Used {
		t.Errorf("pairings %+v, %v", pairings, err)
	}
	d.wantRefused(code, chrome, ErrUnknownCode)
}

func TestCodesExpire(t *testing.T) {
	d := newTestDesk(t)
	early, late := d.code(), d.code()
	d.clock = d.clock.Add(CodeLife - 2*time.Second)
	d.mustPair(early, chrome)
	d.clock = d.clock.Add(3 * time.Second)
	d.wantRefused(late, chrome, ErrUnknownCode)
	// The retry has the same end.
	d.wantRefused(early, chrome, ErrUnknownCode)
}

func TestFiveWrongGuessesVoidEveryCode(t *testing.T) {
	d := newTestDesk(t)
	extension := d.mustPair(d.code(), chrome)
	by, _, err := d.Authenticate(extension.Token)
	if err != nil {
		t.Fatal(err)
	}
	first, second, page := d.code(), d.code(), d.NewGUICode(3, by).Text
	for i := range maxWrong - 1 {
		d.wantRefused(wrongCode(i), chrome, ErrUnknownCode)
	}
	d.wantRefused(wrongCode(5), chrome, ErrTooManyWrong)
	d.wantRefused(first, chrome, ErrUnknownCode)
	d.wantRefused(second, chrome, ErrUnknownCode)
	d.wantRefused(page, gui, ErrUnknownCode)
	if !d.works(extension.Token) {
		t.Error("the guesses ended a pairing")
	}
	d.mustPair(d.code(), chrome)
}

func TestFourWrongGuessesDoNot(t *testing.T) {
	d := newTestDesk(t)
	code := d.code()
	for i := range maxWrong - 1 {
		d.wantRefused(wrongCode(i), chrome, ErrUnknownCode)
	}
	d.mustPair(code, chrome)
}

func TestOnlyExtensionsPair(t *testing.T) {
	d := newTestDesk(t)
	code := d.code()
	for _, origin := range []string{"", "null", "https://example.com", "http://localhost:47811", "http://127.0.0.1:47812",
		"chrome-extension://", "chrome-extension://a/b", "chrome-extension://a.example.com", "xchrome-extension://a", "chrome-extension://a\nb"} {
		d.wantRefused(code, origin, ErrInvalidOrigin)
	}
	// The service's own pages need a code of their own kind.
	d.wantRefused(code, gui, ErrOriginKind)
	for _, name := range []string{"", " ", "a\nb", strings.Repeat("é", 101), "\xff"} {
		_, err := d.Pair(code, name, chrome)
		if !errors.Is(err, ErrInvalidName) {
			t.Errorf("name %q: %v", name, err)
		}
	}
	for _, origin := range []string{chrome, firefox, "safari-web-extension://0D5B0B5E-1111-4222-8333-444455556666"} {
		d.mustPair(d.code(), origin)
	}
}

func TestPagesOfTheService(t *testing.T) {
	d := newTestDesk(t)
	extension := d.mustPair(d.code(), chrome)
	by, _, err := d.Authenticate(extension.Token)
	if err != nil {
		t.Fatal(err)
	}
	d.wantRefused(d.NewGUICode(3, by).Text, chrome, ErrOriginKind)
	late := d.NewGUICode(3, by)
	d.clock = d.clock.Add(GUICodeLife + time.Second)
	d.wantRefused(late.Text, gui, ErrUnknownCode)
	page := d.mustPair(d.NewGUICode(3, by).Text, gui)
	if !d.works(page.Token) {
		t.Fatal("the page's token does not work")
	}
	pageBy, _, err := d.Authenticate(page.Token)
	if err != nil || !pageBy.Temporary() || pageBy.Origin != gui {
		t.Errorf("%+v, %v", pageBy, err)
	}
	opened := d.mustPair(d.NewGUICode(3, pageBy).Text, gui)
	data, err := os.ReadFile(filepath.Join(string(d.folder.Dir()), string(pairingsFile)))
	if err != nil || strings.Contains(string(data), page.ID) || strings.Contains(string(data), page.Secret) {
		t.Errorf("the page's pairing is in the file, or %v", err)
	}
	restarted := NewDesk(d.folder, gui)
	_, ok, err := restarted.Authenticate(page.Token)
	if ok || err != nil {
		t.Errorf("the page's token outlived the service: %v", err)
	}
	_, ok, err = restarted.Authenticate(extension.Token)
	if !ok || err != nil {
		t.Errorf("the extension's token did not: %v", err)
	}
	// Another program, `javert pair remove`, ends all three.
	_, err = NewDesk(d.folder, "").Remove(extension.ID)
	if err != nil || d.works(extension.Token) || d.works(page.Token) || d.works(opened.Token) {
		t.Errorf("a token still works, or %v", err)
	}
	pairings, err := d.Pairings()
	if err != nil || len(pairings) != 0 {
		t.Errorf("pairings %+v, %v", pairings, err)
	}
	_, err = d.Remove(extension.ID)
	if !errors.Is(err, ErrNoPairing) {
		t.Errorf("removed twice: %v", err)
	}
}

func TestTheFileHasNoTokensOrCodes(t *testing.T) {
	d := newTestDesk(t)
	code := d.code()
	g := d.mustPair(code, chrome)
	data, err := os.ReadFile(filepath.Join(string(d.folder.Dir()), string(pairingsFile)))
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{g.Token, code, strings.ReplaceAll(code, "-", "")} {
		if strings.Contains(string(data), text) {
			t.Errorf("the file has %s", text)
		}
	}
}

// TestProof has the example that docs/api.md shows. The expected proof was
// worked out with OpenSSL.
func TestProof(t *testing.T) {
	const secret = "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8"
	const challenge = "Zm9vYmFyZm9vYmFyZm9vYmFyZm9vYmFy"
	got, err := Proof(secret, 47811, challenge)
	if err != nil || got != wantProof {
		t.Errorf("got %s, %v", got, err)
	}
	if !CheckProof(secret, 47811, challenge, got) {
		t.Error("the right proof is refused")
	}
	other := "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh4"
	if CheckProof(secret, 47812, challenge, got) || CheckProof(secret, 47811, challenge+"A", got) ||
		CheckProof(other, 47811, challenge, got) || CheckProof(secret, 47811, challenge, "") || CheckProof("", 47811, challenge, got) {
		t.Error("a wrong proof is accepted")
	}
	for _, bad := range []string{"", strings.Repeat("a", 21), strings.Repeat("a", 129), strings.Repeat("a", 22) + "\n", strings.Repeat("a", 22) + "+"} {
		if ValidChallenge(bad) {
			t.Errorf("challenge %q", bad)
		}
	}
}
