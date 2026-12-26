package store

import (
	"slices"
	"testing"

	"github.com/shusfun/weir/internal/store/ent/node"
)

func TestAssetIncrementalMigration(t *testing.T) {
	for name, open := range backends(t) {
		t.Run(name, func(t *testing.T) {
			s := open(t)
			if s.Driver == DriverPostgres {
				lock := s.Lock.(pgLocker)
				lock.db.SetMaxOpenConns(1)
			}
			ctx := t.Context()

			u := s.Ent.User.Create().
				SetEmail("asset-mig@example.test").
				SetPasswordHash("pw-hash").
				SaveX(ctx)
			lnk := s.Ent.Link.Create().
				SetUserID(u.ID).
				SetName("sub-1").
				SetToken("sub-token-keep").
				SaveX(ctx)
			g := s.Ent.Gate.Create().
				SetName("hk-1").
				SetPublicKey("pk-keep-1").
				SetPublicHost("203.0.113.10").
				SaveX(ctx)
			ex := s.Ent.Exit.Create().
				SetGateID(g.ID).
				SetKind("socks5").
				SetRemark("upstream-socks").
				SetAddress("198.51.100.2").
				SetPort(1080).
				SetUsername("u1").
				SetPassword("secret-pass").
				SetLink("socks://link-keep").
				SetTag("socks-keep").
				SaveX(ctx)
			n := s.Ent.Node.Create().
				SetGateID(g.ID).
				SetRole(node.RoleClient).
				SetName("vless-1").
				SetKernel("xray").
				SetProtocol("vless").
				SetPort(20443).
				SetSettings(map[string]any{"private_key": "priv-keep"}).
				SetExitID(ex.ID).
				SaveX(ctx)
			cred := s.Ent.Credential.Create().
				SetUserID(u.ID).
				SetNodeID(n.ID).
				SetStatsKey("stats-keep").
				SetUUID("uuid-keep-1234").
				SetPassword("cred-pw-keep").
				SaveX(ctx)

			// Downgrade tables to pre-asset-metadata schema (before 2026121301) while keeping rows intact.
			downgradeStmts := []string{
				`ALTER TABLE gates DROP COLUMN provider_name`,
				`ALTER TABLE gates DROP COLUMN provider_url`,
				`ALTER TABLE gates DROP COLUMN renewal_cycle`,
				`ALTER TABLE gates DROP COLUMN renewal_amount_minor`,
				`ALTER TABLE gates DROP COLUMN renewal_currency`,
				`ALTER TABLE exits DROP COLUMN provider_name`,
				`ALTER TABLE exits DROP COLUMN provider_url`,
				`ALTER TABLE exits DROP COLUMN renewal_cycle`,
				`ALTER TABLE exits DROP COLUMN renewal_amount_minor`,
				`ALTER TABLE exits DROP COLUMN renewal_currency`,
				`ALTER TABLE nodes DROP COLUMN tags`,
				`UPDATE schema_migrations SET version='2026121001',checksum='previous-release',status='applied',stage='complete'`,
			}
			for _, stmt := range downgradeStmts {
				if _, err := s.DB.ExecContext(ctx, stmt); err != nil {
					t.Fatalf("exec %q: %v", stmt, err)
				}
			}

			// Run incremental migration twice to verify idempotency.
			for i := 0; i < 2; i++ {
				if err := s.migrate(ctx, ""); err != nil {
					t.Fatalf("migrate pass %d: %v", i+1, err)
				}
			}

			// Existing IDs, credentials, tokens, and columns remain intact; new fields default to zero/nil/empty.
			gotUser := s.Ent.User.GetX(ctx, u.ID)
			if gotUser.PasswordHash != "pw-hash" {
				t.Fatalf("user data altered: %+v", gotUser)
			}
			gotLink := s.Ent.Link.GetX(ctx, lnk.ID)
			if gotLink.Token != "sub-token-keep" || gotLink.UserID != u.ID {
				t.Fatalf("link token data altered: %+v", gotLink)
			}
			gotCred := s.Ent.Credential.GetX(ctx, cred.ID)
			if gotCred.UUID != "uuid-keep-1234" || gotCred.Password != "cred-pw-keep" {
				t.Fatalf("credential data altered: %+v", gotCred)
			}
			gotGate := s.Ent.Gate.GetX(ctx, g.ID)
			if gotGate.PublicKey != "pk-keep-1" || gotGate.PublicHost != "203.0.113.10" {
				t.Fatalf("gate data altered: %+v", gotGate)
			}
			if gotGate.ProviderName != "" || gotGate.ProviderURL != "" || gotGate.RenewalCycle != "" || gotGate.RenewalAmountMinor != nil || gotGate.RenewalCurrency != "" {
				t.Fatalf("expected zero/nil asset fields on migrated gate: %+v", gotGate)
			}
			gotExit := s.Ent.Exit.GetX(ctx, ex.ID)
			if gotExit.Password != "secret-pass" || gotExit.Link != "socks://link-keep" || gotExit.Tag != "socks-keep" {
				t.Fatalf("exit data altered: %+v", gotExit)
			}
			if gotExit.ProviderName != "" || gotExit.ProviderURL != "" || gotExit.RenewalCycle != "" || gotExit.RenewalAmountMinor != nil || gotExit.RenewalCurrency != "" {
				t.Fatalf("expected zero/nil asset fields on migrated exit: %+v", gotExit)
			}
			gotNode := s.Ent.Node.GetX(ctx, n.ID)
			if gotNode.Port == nil || *gotNode.Port != 20443 || gotNode.Settings["private_key"] != "priv-keep" {
				t.Fatalf("node data altered: %+v", gotNode)
			}
			if len(gotNode.Tags) != 0 {
				t.Fatalf("expected empty tags on migrated node, got %v", gotNode.Tags)
			}

			// Verify 0 vs nil distinction on renewal_amount_minor and tags persistence on node.
			gZero := s.Ent.Gate.UpdateOneID(g.ID).
				SetProviderName("CloudProvider").
				SetProviderURL("https://provider.example").
				SetRenewalCycle("monthly").
				SetRenewalAmountMinor(0).
				SetRenewalCurrency("USD").
				SaveX(ctx)
			if gZero.RenewalAmountMinor == nil || *gZero.RenewalAmountMinor != 0 || gZero.ProviderName != "CloudProvider" || gZero.RenewalCurrency != "USD" {
				t.Fatalf("failed to persist zero renewal_amount_minor on gate: %+v", gZero)
			}

			exPaid := s.Ent.Exit.UpdateOneID(ex.ID).
				SetProviderName("UpstreamCo").
				SetProviderURL("https://upstream.example").
				SetRenewalCycle("yearly").
				SetRenewalAmountMinor(1299).
				SetRenewalCurrency("EUR").
				SaveX(ctx)
			if exPaid.RenewalAmountMinor == nil || *exPaid.RenewalAmountMinor != 1299 || exPaid.RenewalCycle != "yearly" {
				t.Fatalf("failed to persist exit asset fields: %+v", exPaid)
			}

			nTagged := s.Ent.Node.UpdateOneID(n.ID).SetTags([]string{"hk", "bgp"}).SaveX(ctx)
			if !slices.Equal(nTagged.Tags, []string{"hk", "bgp"}) {
				t.Fatalf("unexpected node tags: %v", nTagged.Tags)
			}
		})
	}
}
