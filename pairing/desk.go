// Package pairing lets a browser extension prove that the user allowed it to
// use Javert on this computer, and lets Javert prove to the extension that it
// is the program it was paired with.
//
// The user asks for a one-time code in the terminal and types it in the
// extension, which trades it for a token and a secret. The extension sends
// the token with each request. The service uses the secret to answer
// challenges.
package pairing

import (
	"crypto/subtle"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/mikeschinkel/go-dt"

	"github.com/newclarity/javert/userstate"
)

const (
	pairingsFile = dt.Filename("pairings.json")

	maxWrong = 5
	maxName  = 100
	maxPlace = 99
)

// extensionOrigin matches any extension of any browser. Each browser gives
// the same extension another ID, and some give each user another.
var extensionOrigin = regexp.MustCompile(`^(chrome-extension|moz-extension|safari-web-extension)://[A-Za-z0-9][A-Za-z0-9-]{0,99}$`)

// Pairing is a browser, or a GUI page, that may use the service.
type Pairing struct {
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	Origin  string    `json:"origin"`
	Created time.Time `json:"created"`
	// Used reports whether the token was ever used.
	Used bool `json:"used"`
	// Parent is the pairing that asked for a GUI page's code. The page's
	// pairing ends with it.
	Parent string `json:"parent,omitempty"`
	// TokenHash is all that is kept of the token.
	TokenHash string `json:"token_hash"`
	// Secret must be kept as it is, to answer challenges with.
	Secret string `json:"secret"`
}

// Temporary reports whether the pairing ends when the service stops.
func (p Pairing) Temporary() bool {
	return p.Parent != ""
}

// openCode is a code that can still be used.
type openCode struct {
	Hash    string    `json:"hash"`
	Expires time.Time `json:"expires"`
	Parent  string    `json:"parent,omitempty"`
	// Pairing is the one the code was traded for, if the reply may have been
	// lost: its token has not been used yet.
	Pairing string `json:"pairing,omitempty"`
}

// book is everything there is to remember.
type book struct {
	Codes    []openCode `json:"codes"`
	Pairings []Pairing  `json:"pairings"`
}

// Granted is what a code is traded for. It is not shown again.
type Granted struct {
	ID, Token, Secret string
}

// Desk hands out codes and tokens, and checks them.
type Desk struct {
	folder *userstate.Folder
	// ownOrigin is that of the service's own pages.
	ownOrigin string
	now       func() time.Time

	mu sync.Mutex
	// pages holds the codes and pairings of GUI pages, in memory only.
	pages book
	// wrong counts the guesses since a code was last voided or none was open.
	wrong int
}

// NewDesk returns the desk that keeps its files in folder. ownOrigin is "" in
// a program that is not the service.
func NewDesk(folder *userstate.Folder, ownOrigin string) *Desk {
	return &Desk{folder: folder, ownOrigin: ownOrigin, now: time.Now}
}

// NewCode opens a code for a browser extension. place is that of the
// service's port in its list, counting from 1.
func (d *Desk) NewCode(place int) (code Code, err error) {
	var b book

	if place < 1 || place > maxPlace {
		err = NewErr(ErrInvalidPlace, "place", place)
		goto end
	}
	err = d.folder.Update(pairingsFile, &b, func() error {
		code = b.open(place, "", d.now(), CodeLife)
		return nil
	})
end:
	return code, err
}

// NewGUICode opens a code for a page of the service's own, on behalf of the
// pairing that asks.
func (d *Desk) NewGUICode(place int, by Pairing) Code {
	d.mu.Lock()
	defer d.mu.Unlock()
	parent := by.ID
	if by.Temporary() {
		parent = by.Parent
	}
	return d.pages.open(place, parent, d.now(), GUICodeLife)
}

func (b *book) open(place int, parent string, now time.Time, life time.Duration) (code Code) {
	b.dropExpired(now)
	code = Code{Text: newText(place), Expires: now.Add(life).UTC().Truncate(time.Second)}
	b.Codes = append(b.Codes, openCode{Hash: hashCode(code.Text), Expires: code.Expires, Parent: parent})
	return code
}

func (b *book) dropExpired(now time.Time) {
	b.Codes = slices.DeleteFunc(b.Codes, func(c openCode) bool { return !now.Before(c.Expires) })
}

func (b *book) findCode(hashed string) (found int) {
	found = -1
	for i, c := range b.Codes {
		if same(c.Hash, hashed) {
			found = i
		}
	}
	return found
}

func (b *book) findPairing(id string) int {
	return slices.IndexFunc(b.Pairings, func(p Pairing) bool { return p.ID == id })
}

func same(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// ExtensionOrigin reports whether origin is that of a browser extension.
func ExtensionOrigin(origin string) bool {
	return extensionOrigin.MatchString(origin)
}

// Pair trades a code for a token. Until the token is first used, the same
// origin may trade the same code again, in case the reply was lost; only the
// newest token works. Every refusal is an ErrRefused.
func (d *Desk) Pair(text, name, origin string) (granted Granted, err error) {
	var handled bool

	d.mu.Lock()
	defer d.mu.Unlock()
	if !ExtensionOrigin(origin) && (d.ownOrigin == "" || origin != d.ownOrigin) {
		err = NewErr(ErrRefused, ErrInvalidOrigin, "from", origin)
		goto end
	}
	if !validName(name) {
		err = NewErr(ErrInvalidName)
		goto end
	}
	granted, handled, err = d.pages.trade(hashCode(text), name, origin, d.now(), origin == d.ownOrigin)
	if handled {
		goto end
	}
	granted, err = d.pairExtension(hashCode(text), name, origin)
end:
	return granted, err
}

// pairExtension looks for the code among those made in the terminal.
func (d *Desk) pairExtension(hashed, name, origin string) (granted Granted, err error) {
	var b book
	var refused error

	err = d.folder.Update(pairingsFile, &b, func() error {
		var handled bool
		granted, handled, refused = b.trade(hashed, name, origin, d.now(), ExtensionOrigin(origin))
		if !handled {
			refused = d.countWrong(&b)
		}
		// What a refusal changes, such as voiding the codes, is saved too.
		return nil
	})
	if err == nil {
		err = refused
	}
	return granted, err
}

// trade gives a token for a code. handled is false if the book has no such
// code.
func (b *book) trade(hashed, name, origin string, now time.Time, rightKind bool) (granted Granted, handled bool, err error) {
	var i, earlier int
	var p Pairing

	b.dropExpired(now)
	i = b.findCode(hashed)
	if i < 0 {
		goto end
	}
	if !rightKind {
		handled = true
		err = NewErr(ErrRefused, ErrOriginKind, "from", origin)
		goto end
	}
	handled = true
	earlier = b.findPairing(b.Codes[i].Pairing)
	p = Pairing{ID: newID(), Parent: b.Codes[i].Parent}
	if earlier >= 0 {
		p = b.Pairings[earlier]
		if p.Origin != origin {
			err = NewErr(ErrRefused, ErrOtherOrigin, "from", origin)
			goto end
		}
		b.Pairings = slices.Delete(b.Pairings, earlier, earlier+1)
	}
	granted = Granted{ID: p.ID, Token: newSecret(), Secret: newSecret()}
	p.Name, p.Origin, p.Created = name, origin, now.UTC().Truncate(time.Second)
	p.TokenHash, p.Secret = hash(granted.Token), granted.Secret
	b.Pairings = append(b.Pairings, p)
	b.Codes[i].Pairing = p.ID
end:
	return granted, handled, err
}

// countWrong counts a guess, and after too many voids every open code.
func (d *Desk) countWrong(b *book) (err error) {
	d.pages.dropExpired(d.now())
	if len(b.Codes)+len(d.pages.Codes) == 0 {
		d.wrong = 0
		err = NewErr(ErrRefused, ErrUnknownCode)
		goto end
	}
	d.wrong++
	if d.wrong < maxWrong {
		err = NewErr(ErrRefused, ErrUnknownCode, "wrong_guesses", d.wrong)
		goto end
	}
	d.wrong = 0
	b.Codes, d.pages.Codes = nil, nil
	err = NewErr(ErrRefused, ErrTooManyWrong)
end:
	return err
}

func validName(name string) bool {
	return strings.TrimSpace(name) != "" && utf8.ValidString(name) && utf8.RuneCountInString(name) <= maxName &&
		!strings.ContainsFunc(name, unicode.IsControl)
}

// Authenticate returns the pairing that a token belongs to. The first use of
// a token closes the code it came from.
func (d *Desk) Authenticate(token string) (p Pairing, ok bool, err error) {
	var b book
	var hashed string

	d.mu.Lock()
	defer d.mu.Unlock()
	if token == "" {
		goto end
	}
	hashed = hash(token)
	err = d.folder.Read(pairingsFile, &b)
	if err != nil {
		goto end
	}
	p, ok = d.pages.holder(hashed)
	if ok {
		ok = b.findPairing(p.Parent) >= 0
		d.pages.use(p.ID)
		goto end
	}
	p, ok = b.holder(hashed)
	if !ok || p.Used {
		goto end
	}
	b = book{}
	err = d.folder.Update(pairingsFile, &b, func() error {
		// It may have been removed, or given another token, just now.
		p, ok = b.holder(hashed)
		if ok {
			b.use(p.ID)
		}
		return nil
	})
end:
	if err != nil || !ok {
		p, ok = Pairing{}, false
	}
	return p, ok, err
}

func (b *book) holder(hashed string) (p Pairing, ok bool) {
	for _, candidate := range b.Pairings {
		if same(candidate.TokenHash, hashed) {
			p, ok = candidate, true
		}
	}
	return p, ok
}

func (b *book) use(id string) {
	b.Pairings[b.findPairing(id)].Used = true
	b.Codes = slices.DeleteFunc(b.Codes, func(c openCode) bool { return c.Pairing == id })
}

// Pairings returns the pairings, oldest first.
func (d *Desk) Pairings() (pairings []Pairing, err error) {
	var b book

	d.mu.Lock()
	defer d.mu.Unlock()
	err = d.folder.Read(pairingsFile, &b)
	if err != nil {
		goto end
	}
	pairings = b.Pairings
	for _, page := range d.pages.Pairings {
		if b.findPairing(page.Parent) >= 0 {
			pairings = append(pairings, page)
		}
	}
	slices.SortStableFunc(pairings, func(a, b Pairing) int { return a.Created.Compare(b.Created) })
end:
	return pairings, err
}

// Find returns one pairing, or ErrNoPairing.
func (d *Desk) Find(id string) (p Pairing, err error) {
	var pairings []Pairing
	var i int

	pairings, err = d.Pairings()
	if err != nil {
		goto end
	}
	i = slices.IndexFunc(pairings, func(p Pairing) bool { return p.ID == id })
	if i < 0 {
		err = NewErr(ErrNoPairing, "id", id)
		goto end
	}
	p = pairings[i]
end:
	return p, err
}

// Remove ends a pairing, and those of the GUI pages it opened.
func (d *Desk) Remove(id string) (p Pairing, err error) {
	var b book

	p, err = d.Find(id)
	if err != nil {
		goto end
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.pages.remove(id)
	if p.Temporary() {
		goto end
	}
	err = d.folder.Update(pairingsFile, &b, func() error {
		b.remove(id)
		return nil
	})
end:
	return p, err
}

func (b *book) remove(id string) {
	b.Pairings = slices.DeleteFunc(b.Pairings, func(p Pairing) bool { return p.ID == id || p.Parent == id })
	b.Codes = slices.DeleteFunc(b.Codes, func(c openCode) bool { return c.Pairing == id || c.Parent == id })
}
