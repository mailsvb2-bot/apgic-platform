package runtimepostgres

import (
	"context"
	"encoding/json"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/httpapi"
	"net/http"
	"net/http/httptest"
	"os"
	execCommand "os/exec"
	"path/filepath"
	"testing"
	"time"
)

func runStoreSupportBrowser(t *testing.T, store *Checker, admin, owner, foreign, entitlement string) {
	t.Helper()
	adminFixture := newEventRefundOperator(t, store, admin)
	api := httpapi.New(httpapi.Options{Finance: store, FinanceOperations: store, FinanceMFA: store, FinanceMFAKey: adminFixture.mfaKey, ClientSessionKey: adminFixture.key, ClientPersonal: store, Specialists: store, Organizations: store})
	server := httptest.NewServer(api)
	defer server.Close()
	value := func(c *http.Cookie) string { return c.Name + "=" + c.Value }
	data, _ := json.Marshal(map[string]string{"owner": owner, "owner_cookie": value(adminFixture.signedCookie(owner)), "foreign": foreign, "foreign_cookie": value(adminFixture.signedCookie(foreign)), "admin": admin, "admin_cookie": value(adminFixture.session), "secret": adminFixture.secret, "entitlement": entitlement})
	harness, e := filepath.Abs("../../../apps/web/e2e/store-subscription-support-real.mjs")
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := execCommand.CommandContext(ctx, "node", harness)
	cmd.Env = append(os.Environ(), "APGIC_STORE_SUPPORT_TEST_ORIGIN="+server.URL, "APGIC_STORE_SUPPORT_TEST_DATA="+string(data))
	output, e := cmd.CombinedOutput()
	if e != nil {
		t.Fatalf("actual store support journey %v %s", e, output)
	}
	t.Logf("%s", output)
}
