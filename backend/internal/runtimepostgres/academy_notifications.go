package runtimepostgres

import (
	"database/sql"
	"errors"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/academy"
)

func (c *Checker) AcademyNotificationPreferences(actor string) (academy.NotificationPreferences, error) {
	if c == nil || c.db == nil {
		return academy.NotificationPreferences{}, academy.ErrUnavailable
	}
	ctx, cancel := academyContext()
	defer cancel()
	var p academy.NotificationPreferences
	err := c.db.QueryRowContext(ctx, `SELECT COALESCE(p.enabled,false),COALESCE(p.learning_updates,false),COALESCE(p.assessment_results,false),COALESCE(p.certificate_updates,false)
 FROM identities i LEFT JOIN academy_notification_preferences p ON p.identity_id=i.id WHERE i.id=$1::uuid
 AND NOT apgic_account_restricted(i.id) AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=i.id AND d.state<>'REQUESTED')`, actor).
		Scan(&p.Enabled, &p.LearningUpdates, &p.AssessmentResults, &p.CertificateUpdates)
	if err != nil {
		// Missing/restricted identity is not a blank preference. An existing
		// identity with no row projects an explicit opt-out.
		if errors.Is(err, sql.ErrNoRows) {
			return academy.NotificationPreferences{}, academy.ErrDenied
		}
		return academy.NotificationPreferences{}, err
	}
	return p, nil
}

func (c *Checker) AcademySaveNotificationPreferences(actor string, p academy.NotificationPreferences) (academy.NotificationPreferences, error) {
	if c == nil || c.db == nil {
		return academy.NotificationPreferences{}, academy.ErrUnavailable
	}
	if !p.Enabled {
		p.LearningUpdates = false
		p.AssessmentResults = false
		p.CertificateUpdates = false
	}
	ctx, cancel, tx, err := academyBegin(c)
	defer cancel()
	if err != nil {
		return academy.NotificationPreferences{}, err
	}
	defer tx.Rollback()
	var allowed bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM identities i WHERE i.id=$1::uuid AND NOT apgic_account_restricted(i.id)
 AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=i.id AND d.state<>'REQUESTED'))`, actor).Scan(&allowed)
	if err != nil {
		return academy.NotificationPreferences{}, err
	}
	if !allowed {
		return academy.NotificationPreferences{}, academy.ErrDenied
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO academy_notification_preferences(identity_id,enabled,learning_updates,assessment_results,certificate_updates)
 VALUES($1::uuid,$2,$3,$4,$5) ON CONFLICT(identity_id) DO UPDATE
 SET enabled=EXCLUDED.enabled, learning_updates=EXCLUDED.learning_updates,
 assessment_results=EXCLUDED.assessment_results,certificate_updates=EXCLUDED.certificate_updates,
 updated_at=now()`, actor, p.Enabled, p.LearningUpdates, p.AssessmentResults, p.CertificateUpdates)
	if err != nil {
		return academy.NotificationPreferences{}, err
	}
	if err = academyEvent(ctx, tx, actor, "academy/notifications/"+actor,
		"academy.notification.preferences.changed", map[string]any{"enabled": p.Enabled}); err != nil {
		return academy.NotificationPreferences{}, err
	}
	if err = tx.Commit(); err != nil {
		return academy.NotificationPreferences{}, err
	}
	return p, nil
}
