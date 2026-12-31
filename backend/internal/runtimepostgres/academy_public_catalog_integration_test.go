package runtimepostgres

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/academy"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/httpapi"
)

func TestAcademyPublicCatalogPostgres(t *testing.T) {
	dsn := os.Getenv("APGIC_PUBLIC_ACADEMY_CATALOG_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires isolated empty migrated PostgreSQL")
	}
	ctx := context.Background()
	store, err := Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	id := func() string {
		v, e := academyID()
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	author := id()
	makeCourse := func(title string, published bool) academy.Course {
		c, e := store.AcademyCreateStandaloneDraft(author, title, "Public catalog synthetic fixture", id())
		if e != nil {
			t.Fatal(e)
		}
		if !published {
			return c
		}
		m, e := store.AcademyAddModule(author, c.ID, c.VersionID, academy.Module{Title: "Synthetic module", Ordinal: 1})
		if e != nil {
			t.Fatal(e)
		}
		if _, e = store.AcademyAddLesson(author, c.ID, c.VersionID, m.ID, academy.Lesson{Title: "Catalog continuation lesson", Kind: academy.Reading, Ordinal: 1, Body: "Synthetic content"}); e != nil {
			t.Fatal(e)
		}
		if _, e = store.AcademyDeclareOriginalRights(author, c.ID, c.VersionID, "original/catalog-fixture"); e != nil {
			t.Fatal(e)
		}
		if _, e = store.AcademyPublish(author, c.ID, c.VersionID); e != nil {
			t.Fatal(e)
		}
		if _, e = store.AcademySetCourseOffer(author, c.ID, "FREE", 0); e != nil {
			t.Fatal(e)
		}
		return c
	}
	for i := 0; i < 100; i++ {
		makeCourse(fmt.Sprintf("Catalog example %03d", i/2), true)
	}
	last := makeCourse("ZZZ Психотерапия 101", true)
	hidden := makeCourse("ZZZZ hidden draft", false)
	paid := makeCourse("ZZZZ unpublished paid", true)
	if _, err = store.AcademySetCourseOffer(author, paid.ID, "PAID", 10000); err != nil {
		t.Fatal(err)
	}
	api := httpapi.New(httpapi.Options{Academy: store, ClientPersonal: store, Specialists: store, ClientSessionKey: []byte(strings.Repeat("c", 48))})
	get := func(query string, status int) academy.PublicCourseCatalogPage {
		t.Helper()
		w := httptest.NewRecorder()
		api.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/v1/academy/courses"+query, nil))
		if w.Code != status || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("catalog status %d want %d %s", w.Code, status, w.Body.String())
		}
		if strings.Contains(w.Body.String(), "Synthetic content") || strings.Contains(w.Body.String(), "author_id") {
			t.Fatal("private projection leaked")
		}
		var page academy.PublicCourseCatalogPage
		if status == 200 {
			if e := json.Unmarshal(w.Body.Bytes(), &page); e != nil {
				t.Fatal(e)
			}
		}
		return page
	}
	first := get("", 200)
	if len(first.Courses) != 100 || !academy.ValidPublicCatalogCursor(first.NextCursor) || first.Courses[99].ID != first.NextCursor[:36] {
		t.Fatal("wrong first page")
	}
	seen := map[string]bool{}
	for i, c := range first.Courses {
		if seen[c.ID] || c.State != "PUBLISHED" || c.AuthorID != "" || c.AccessMode != "FREE" || c.ID == last.ID || c.ID == hidden.ID || c.ID == paid.ID {
			t.Fatalf("bad public item %d", i)
		}
		if i > 0 {
			p := first.Courses[i-1]
			if p.Title > c.Title || (p.Title == c.Title && p.ID > c.ID) {
				t.Fatal("unstable keyset sort")
			}
		}
		seen[c.ID] = true
	}
	next := get("?after="+first.NextCursor, 200)
	if len(next.Courses) != 1 || next.Courses[0].ID != last.ID || next.NextCursor != "" || next.AfterCursor != first.NextCursor || seen[next.Courses[0].ID] {
		t.Fatal("missing course 101")
	}
	// Ordinary learner discovery by a localized title and by public description.
	titleSearch := get("?q="+url.QueryEscape(" психотерапия "), 200)
	if titleSearch.SearchQuery != "психотерапия" || len(titleSearch.Courses) != 1 || titleSearch.Courses[0].ID != last.ID || titleSearch.NextCursor != "" {
		t.Fatal("localized title search did not reach later course")
	}
	term := "PUBLIC CATALOG SYNTHETIC"
	matches := get("?q="+url.QueryEscape(term), 200)
	if matches.SearchQuery != term || len(matches.Courses) != 100 || matches.NextCursor == "" || matches.NextCursor == first.NextCursor {
		t.Fatal("description search did not return query-bound continuation")
	}
	matchTail := get("?q="+url.QueryEscape(term)+"&after="+matches.NextCursor, 200)
	if matchTail.SearchQuery != term || matchTail.AfterCursor != matches.NextCursor || len(matchTail.Courses) != 1 || matchTail.Courses[0].ID != last.ID || matchTail.NextCursor != "" {
		t.Fatal("search continuation lost exact course")
	}
	absent := get("?q="+url.QueryEscape("несуществующий курс"), 200)
	if len(absent.Courses) != 0 || absent.SearchQuery != "несуществующий курс" {
		t.Fatal("no-results search incorrect")
	}
	get("?q="+url.QueryEscape("CATALOG EXAMPLE")+"&after="+matches.NextCursor, 409)
	exact := get("?selected="+last.ID, 200)
	if len(exact.Courses) != 1 || exact.Courses[0].VersionID != last.VersionID || exact.NextCursor != "" {
		t.Fatal("missing exact selected course")
	}
	get("?selected="+hidden.ID, 404)
	get("?selected="+paid.ID, 404)
	get("?after="+publicCatalogCursor(hidden.ID, hidden.Title), 409)
	get("?after="+first.NextCursor[:37]+strings.Repeat("f", 64), 409)
	get("?after="+first.NextCursor+"&selected="+last.ID, 400)
	get("?selected="+last.ID+"&selected="+last.ID, 400)
	get("?after=bad", 400)
	// The Web harness and shared native read contract perform actual local signed
	// enrollment from the final page. No checkout or external provider.
	if os.Getenv("APGIC_RUN_ACADEMY_PUBLIC_CATALOG_BROWSER") == "1" {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPost, "https://apgic.ru/v1/academy/session/start", strings.NewReader("{}"))
		r.Header.Set("Origin", "https://apgic.ru")
		r.Header.Set("Content-Type", "application/json")
		api.ServeHTTP(w, r)
		if w.Code != 200 || len(w.Result().Cookies()) != 1 {
			t.Fatalf("signed session %d %s", w.Code, w.Body.String())
		}
		cookie := w.Result().Cookies()[0]
		server := httptest.NewServer(api)
		defer server.Close()
		harness, e := filepath.Abs("../../../apps/web/e2e/academy-public-catalog-real.mjs")
		if e != nil {
			t.Fatal(e)
		}
		fixture, _ := json.Marshal(map[string]string{"cookie": cookie.Name + "=" + cookie.Value, "course": last.ID, "title": last.Title, "cursor": first.NextCursor})
		runCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(runCtx, "node", harness)
		cmd.Env = append(os.Environ(), "APGIC_ACADEMY_CATALOG_ORIGIN="+server.URL, "APGIC_ACADEMY_CATALOG_FIXTURE="+string(fixture))
		output, e := cmd.CombinedOutput()
		if e != nil {
			t.Fatalf("real catalog %v %s", e, output)
		}
		t.Logf("%s", output)
	}
	// Changing the visible anchor's offer makes it hidden; continuation cannot
	// fall through to a different course/page and refresh reveals the final item.
	anchor := first.Courses[99]
	if _, err = store.AcademySetCourseOffer(author, anchor.ID, "PAID", 10000); err != nil {
		t.Fatal(err)
	}
	get("?after="+first.NextCursor, 409)
	get("?selected="+anchor.ID, 404)
	fresh := get("", 200)
	if len(fresh.Courses) != 100 || fresh.NextCursor != "" || fresh.Courses[99].ID != last.ID {
		t.Fatal("hidden anchor not removed")
	}
}
