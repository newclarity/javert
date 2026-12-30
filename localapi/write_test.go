package localapi

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/newclarity/javert/engine"
	"github.com/newclarity/javert/sitequery"
)

// openIce returns a client, and the site "ice" once it is loaded and Hugo has
// answered or failed.
func openIce(t *testing.T) (p *paired, site *openSite) {
	t.Helper()
	p = newClient(t)
	site, err := p.shelf.find("ice")
	if err != nil {
		t.Fatal(err)
	}
	return p, site
}

// saveTitle is a request that saves a title.
func saveTitle(title string) func(ctx context.Context, site *engine.Site) (bool, error) {
	return func(ctx context.Context, site *engine.Site) (reloaded bool, err error) {
		revision, err := site.Revision(ctx)
		if err != nil {
			return false, err
		}
		_, err = site.Save(ctx, engine.Request{By: engine.By{Author: "Ann"}, Message: "test", Base: engine.Base{Revision: revision},
			Edit: func(ctx context.Context, tx *sql.Tx) error {
				_, err := tx.ExecContext(ctx, `UPDATE fields SET value = json_quote(?) WHERE key = 'title'`, title)
				return err
			}})
		return err == nil, err
	}
}

func problemCode(err error) (code string) {
	var p *Problem
	if errors.As(err, &p) {
		code = p.Code
	}
	return code
}

func TestWriteSaves(t *testing.T) {
	p, site := openIce(t)
	asked := func() string {
		text := ""
		err := site.read(t.Context(), func(q sitequery.Querier) error {
			return q.QueryRowContext(t.Context(), `SELECT urls_error FROM site`).Scan(&text)
		})
		if err != nil {
			t.Fatal(err)
		}
		return text
	}
	err := site.write(t.Context(), saveTitle("Saved"))
	if err != nil {
		t.Fatal(err)
	}
	if got := p.do("GET", "/sites/ice/pages?q=Saved").json["total"]; got == 0.0 {
		t.Error("the edit is not in the database")
	}
	// Hugo is asked again, or the reason why it cannot be is there again.
	const notAsked = "Hugo has not been asked"
	for tries := 0; strings.HasPrefix(asked(), notAsked); tries++ {
		if tries > 200 {
			t.Fatal("Hugo was not asked for the URLs")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// TestWriteSettlesALoadThatWasRefused saves the edits that kept the site from
// being loaded.
func TestWriteSettlesALoadThatWasRefused(t *testing.T) {
	p, site := openIce(t)
	_, err := site.engine.DB().ExecContext(t.Context(), `UPDATE fields SET value = '"Edited"' WHERE key = 'title'`)
	if err != nil {
		t.Fatal(err)
	}
	p.want(p.do("POST", "/sites/ice/load"), 409, CodeUnsavedEdits)
	err = site.write(t.Context(), saveTitle("Mine"))
	if problemCode(err) != CodeUnsavedEdits {
		t.Errorf("error = %v", err)
	}
	if p.do("GET", "/sites/ice").json["unsaved_edits"] != true {
		t.Error("a refused save settled the load")
	}
	err = site.write(t.Context(), func(ctx context.Context, site *engine.Site) (bool, error) {
		revision, err := site.Revision(ctx)
		if err != nil {
			return false, err
		}
		_, err = site.Save(ctx, engine.Request{By: engine.By{Author: "Ann"}, Message: "test", Base: engine.Base{Revision: revision}})
		return err == nil, err
	})
	if err != nil {
		t.Fatal(err)
	}
	if p.do("GET", "/sites/ice").json["unsaved_edits"] != false {
		t.Error("the site still says that it has unsaved edits")
	}
}

func TestWriteProblems(t *testing.T) {
	_, site := openIce(t)
	config := filepath.Join(string(site.listed.Folder), "hugo.yaml")
	text, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	err = os.WriteFile(config, []byte("title: [\n"), 0o644)
	if err != nil {
		t.Fatal(err)
	}
	err = site.write(t.Context(), func(ctx context.Context, site *engine.Site) (bool, error) {
		return false, site.Load(ctx, engine.Refuse)
	})
	if problemCode(err) != CodeSiteUnreadable || strings.Contains(err.(*Problem).Detail, string(site.listed.Folder)) {
		t.Errorf("a broken config: %v", err)
	}
	err = os.WriteFile(config, text, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	own := newProblem(CodeNotFound, "mine", nil)
	err = site.write(t.Context(), func(context.Context, *engine.Site) (bool, error) { return false, own })
	if !errors.Is(err, own) {
		t.Errorf("the request's own problem became %v", err)
	}
	err = site.write(t.Context(), func(context.Context, *engine.Site) (bool, error) {
		return false, engine.NewErr(engine.ErrSavedNotLoaded, engine.ErrLoading)
	})
	if err == nil || problemCode(err) != "" {
		t.Errorf("saved but not loaded became %v", err)
	}
}

// TestWritesTakeTurns checks that one waits for the other, that reading does
// not wait, and that closing the site ends the context of a write.
func TestWritesTakeTurns(t *testing.T) {
	p, site := openIce(t)
	started, second := make(chan struct{}), make(chan error, 1)
	first := make(chan error, 1)
	go func() {
		first <- site.write(context.Background(), func(ctx context.Context, _ *engine.Site) (bool, error) {
			close(started)
			<-ctx.Done()
			return false, ctx.Err()
		})
	}()
	<-started
	go func() { second <- site.write(context.Background(), saveTitle("Late")) }()
	if got := p.do("GET", "/sites/ice/pages").StatusCode; got != 200 {
		t.Errorf("reading during a write gives %d", got)
	}
	select {
	case err := <-second:
		t.Fatalf("the second write did not wait: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	_, err := p.list.Remove("ice")
	if err != nil {
		t.Fatal(err)
	}
	err = <-first
	if !errors.Is(err, context.Canceled) {
		t.Errorf("the first write ended with %v", err)
	}
	// The second one got its turn before the site was closed, or after.
	err = <-second
	if err != nil && problemCode(err) != CodeNotFound && !errors.Is(err, context.Canceled) {
		t.Errorf("the second write ended with %v", err)
	}
	p.want(p.do("GET", "/sites/ice"), 404, CodeNotFound)
}

func TestWriteBeforeTheSiteIsLoaded(t *testing.T) {
	site := &openSite{life: t.Context(), state: Loading}
	err := site.write(t.Context(), func(context.Context, *engine.Site) (bool, error) {
		t.Error("it was called")
		return false, nil
	})
	if problemCode(err) != CodeSiteNotReady {
		t.Errorf("error = %v", err)
	}
}

// TestServiceNoticesACommand loads the site from another program, which makes
// the URLs unknown, and waits for the service to ask Hugo again.
func TestServiceNoticesACommand(t *testing.T) {
	p, site := openIce(t)
	reason := func() string { return p.do("GET", "/sites/ice").json["urls_error"].(string) }
	settled := func(when string) {
		for end := time.Now().Add(30 * time.Second); reason() == engine.URLsNotAsked; time.Sleep(20 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("%s: Hugo was not asked", when)
			}
		}
	}
	settled("at first")
	database, err := site.database()
	if err != nil {
		t.Fatal(err)
	}
	command, err := engine.Open(t.Context(), engine.Options{Store: site.store, Database: database})
	if err != nil {
		t.Fatal(err)
	}
	err = errors.Join(command.Load(t.Context(), engine.Refuse), command.Close())
	if err != nil {
		t.Fatal(err)
	}
	settled("after the command")
}
