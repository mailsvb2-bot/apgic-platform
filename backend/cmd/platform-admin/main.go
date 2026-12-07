package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/runtimepostgres"
)

func main() {
	actor := flag.String("identity-id", "", "Administrator identity UUID")
	email := flag.String("verified-email", "", "Resolve confirmed email instead of UUID")
	approver := flag.String("approved-by", "", "Approving operator")
	approval := flag.String("approval-ref", "", "Controlled approval reference")
	revoke := flag.Bool("revoke", false, "Revoke platform overview authority")
	flag.Parse()
	if (*actor == "") == (*email == "") {
		log.Fatal("provide exactly one of -identity-id or -verified-email")
	}
	store, err := runtimepostgres.Open(context.Background(), os.Getenv("APGIC_DATABASE_URL"))
	if err != nil {
		log.Fatal(err)
	}
	defer store.Close()
	if *email != "" {
		*actor, err = store.VerifiedAccountIdentity(context.Background(), *email)
		if err != nil {
			log.Fatal("confirmed active email account not found")
		}
	}
	if err = store.SetPlatformAdminGrant(context.Background(), *actor, *approver, *approval, *revoke); err != nil {
		log.Fatal(err)
	}
	fmt.Println("PLATFORM_ADMIN_GRANT_UPDATED")
}
