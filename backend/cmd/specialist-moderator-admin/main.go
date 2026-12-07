package main

import (
	"context"
	"encoding/base64"
	"flag"
	"fmt"
	"log"
	"os"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/runtimepostgres"
)

func main() {
	actor := flag.String("identity-id", "", "Moderator identity UUID")
	email := flag.String("verified-email", "", "Resolve confirmed email instead of UUID")
	approver := flag.String("approved-by", "", "Approving operator")
	approval := flag.String("approval-ref", "", "Controlled approval reference")
	revoke := flag.Bool("revoke", false, "Revoke moderator authority and erase its possession factor")
	flag.Parse()
	if (*actor == "") == (*email == "") {
		log.Fatal("provide exactly one of -identity-id or -verified-email")
	}
	if *revoke {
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
		if err := store.RevokeSpecialistModerator(context.Background(), *actor); err != nil {
			log.Fatal(err)
		}
		fmt.Println("MODERATOR_REVOKED")
		return
	}
	decoded, err := base64.StdEncoding.Strict().DecodeString(os.Getenv("APGIC_MODERATION_MFA_KEY_BASE64"))
	if err != nil || len(decoded) != 32 {
		log.Fatal("moderation key must contain 32 bytes")
	}
	var key [32]byte
	copy(key[:], decoded)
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
	secret, err := store.ProvisionSpecialistModerator(context.Background(), *actor, *approver, *approval, key)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("TOTP_SECRET_BASE32=" + secret)
}
