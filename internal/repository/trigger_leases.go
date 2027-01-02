package repository

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"
)

// A trigger that asks its service from within the process, as a Telegram Trigger
// that polls does, has a webhook binding and no row of its own to lease. Its lease
// is a claim in webhook_deliveries, on the trigger's route and under a name that no
// sender gives a delivery: the owner stands where a delivery has its execution.

// pollerLease is the delivery ID that a route is leased under.
const pollerLease = "lease of the process that polls"

// leasedAtOnce bounds the rows of one statement.
const leasedAtOnce = 500

// LeaseTriggers takes or renews for owner the lease of each trigger that no other
// owner has, and answers with the routes that are owner's now.
//
// Leases are judged by PostgreSQL's own clock. Only one process uses a SQLite file,
// and there every trigger is its own: a lease would keep a restarted server from
// the triggers of the one that died.
func (store *GORMWorkflowStore) LeaseTriggers(ctx context.Context, owner string, triggers []WebhookBinding, lease time.Duration) (map[string]bool, error) {
	if strings.TrimSpace(owner) == "" || lease <= 0 {
		return nil, errors.New("trigger leases need an owner and a length")
	}
	held := make(map[string]bool, len(triggers))
	tenants := make(map[string]string, len(triggers))
	routes := make([]string, 0, len(triggers))
	for _, trigger := range triggers {
		if _, known := tenants[trigger.Route]; known || trigger.Route == "" {
			continue
		}
		if trigger.TenantID == "" {
			return nil, ErrTenantRequired
		}
		tenants[trigger.Route] = trigger.TenantID
		routes = append(routes, trigger.Route)
	}
	db := store.db.WithContext(ctx)
	if db.Name() != "postgres" {
		for _, route := range routes {
			held[route] = true
		}
		return held, nil
	}
	// In one order, so that two processes never wait for each other.
	slices.Sort(routes)
	for some := range slices.Chunk(routes, leasedAtOnce) {
		if err := leaseRoutes(db, owner, some, tenants, lease, held); err != nil {
			return nil, err
		}
	}
	return held, nil
}

func leaseRoutes(db *gorm.DB, owner string, routes []string, tenants map[string]string, lease time.Duration, held map[string]bool) error {
	now, err := leaseTime(db)
	if err != nil {
		return err
	}
	// Read first: most of the time all of them are somebody else's, and an
	// insert that finds a row locks it even when it may not change it.
	var taken []string
	if err := db.Model(&webhookDeliveryModel{}).
		Where("delivery_id = ? AND route IN ? AND execution_id <> ? AND expires_at >= ?", pollerLease, routes, owner, now).
		Pluck("route", &taken).Error; err != nil {
		return fmt.Errorf("find leased triggers: %w", err)
	}
	var rows []string
	var values []any
	for _, route := range routes {
		if !slices.Contains(taken, route) {
			rows = append(rows, "(?, ?, ?, ?, ?, ?)")
			values = append(values, tenants[route], route, pollerLease, owner, now.Add(lease), now)
		}
	}
	if len(rows) == 0 {
		return nil
	}
	table := db.NamingStrategy.TableName("webhook_deliveries")
	var leased []string
	if err := db.Raw("INSERT INTO "+table+" (tenant_id, route, delivery_id, execution_id, expires_at, created_at) VALUES "+strings.Join(rows, ", ")+
		" ON CONFLICT (route, delivery_id) DO UPDATE SET tenant_id = excluded.tenant_id, execution_id = excluded.execution_id, expires_at = excluded.expires_at"+
		" WHERE "+table+".execution_id = excluded.execution_id OR "+table+".expires_at < ? RETURNING route",
		append(values, now)...).Scan(&leased).Error; err != nil {
		return fmt.Errorf("lease triggers: %w", err)
	}
	for _, route := range leased {
		held[route] = true
	}
	return nil
}

// ReleaseTriggers gives back the leases that owner has on the routes, for any
// process to take at once.
func (store *GORMWorkflowStore) ReleaseTriggers(ctx context.Context, owner string, routes []string) error {
	db := store.db.WithContext(ctx)
	if len(routes) == 0 || db.Name() != "postgres" {
		return nil
	}
	if err := db.Where("delivery_id = ? AND execution_id = ? AND route IN ?", pollerLease, owner, routes).
		Delete(&webhookDeliveryModel{}).Error; err != nil {
		return fmt.Errorf("release triggers: %w", err)
	}
	return nil
}
