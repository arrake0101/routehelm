package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"routehelm/internal/vault"
)

type LegacyImportReport struct {
	HostsImported       int      `json:"hostsImported"`
	CredentialsImported int      `json:"credentialsImported"`
	CredentialsLocked   int      `json:"credentialsLocked"`
	SanitizedHints      int      `json:"sanitizedHints"`
	Warnings            []string `json:"warnings,omitempty"`
}

// ImportLegacyReadOnly reads a legacy RouteHelm database and DPAPI key file in strict
// immutable read-only mode (never modifying data/ or creating -wal/-shm files),
// sanitizing malformed UTF-8 hints and migrating decryptable credentials + hosts into v1.
func ImportLegacyReadOnly(ctx context.Context, legacyDBPath, legacyDPAPIPath string, st *Store, v *vault.Vault) (LegacyImportReport, error) {
	var report LegacyImportReport
	if st == nil || v == nil {
		return report, errors.New("store and vault cannot be nil")
	}
	absDB, err := filepath.Abs(legacyDBPath)
	if err != nil {
		return report, fmt.Errorf("resolve legacy db path: %w", err)
	}
	if _, err := os.Stat(absDB); err != nil {
		return report, fmt.Errorf("stat legacy db: %w", err)
	}

	uri := "file:" + filepath.ToSlash(absDB) + "?mode=ro&immutable=1"
	legDB, err := sql.Open("sqlite", uri)
	if err != nil {
		return report, fmt.Errorf("open legacy db read-only: %w", err)
	}
	defer legDB.Close()

	var legacyMasterKey []byte
	if strings.TrimSpace(legacyDPAPIPath) != "" {
		blob, rerr := os.ReadFile(legacyDPAPIPath)
		if rerr != nil {
			report.Warnings = append(report.Warnings, fmt.Sprintf("read legacy dpapi key: %v", rerr))
		} else {
			key, uerr := vault.UnwrapLegacyDPAPI(blob)
			if uerr != nil {
				report.Warnings = append(report.Warnings, fmt.Sprintf("unwrap legacy dpapi key (credentials kept locked): %v", uerr))
			} else {
				legacyMasterKey = key
			}
		}
	}

	credRefMap := make(map[string]string) // legacy cred ref -> v1 vault:// ref
	if hasTable(ctx, legDB, "credentials") {
		rows, err := legDB.QueryContext(ctx, `SELECT COALESCE(ref, ''), COALESCE(label, ''), COALESCE(kind, ''), hint, ciphertext FROM credentials`)
		if err != nil {
			return report, fmt.Errorf("query legacy credentials: %w", err)
		}
		for rows.Next() {
			var (
				refNull, labelNull, kindNull sql.NullString
				rawHint                      []byte
				ciphertext                   []byte
			)
			if err := rows.Scan(&refNull, &labelNull, &kindNull, &rawHint, &ciphertext); err != nil {
				rows.Close()
				return report, fmt.Errorf("scan legacy credential: %w", err)
			}
			ref := strings.TrimSpace(refNull.String)
			if ref == "" {
				continue
			}
			label := labelNull.String
			kind := kindNull.String

			hintStr := string(rawHint)
			if !utf8.Valid(rawHint) {
				report.SanitizedHints++
				hintStr = strings.ToValidUTF8(hintStr, "?")
			}
			cleanLabel := strings.ToValidUTF8(strings.TrimSpace(label), "?")
			if cleanLabel == "" {
				cleanLabel = ref
			}
			_ = hintStr

			if len(legacyMasterKey) != 32 {
				report.CredentialsLocked++
				report.Warnings = append(report.Warnings, fmt.Sprintf("locked legacy credential %s: master key unavailable", ref))
				continue
			}

			payload, derr := vault.DecryptLegacyCiphertext(legacyMasterKey, ref, kind, ciphertext)
			if derr != nil {
				report.CredentialsLocked++
				report.Warnings = append(report.Warnings, fmt.Sprintf("locked legacy credential %s: %v", ref, derr))
				continue
			}

			v1Ref := legacyRefToVaultRef(ref, kind)
			if _, serr := v.StoreWithRef(ctx, v1Ref, cleanLabel, kind, ref, payload); serr != nil {
				report.CredentialsLocked++
				report.Warnings = append(report.Warnings, fmt.Sprintf("import legacy credential %s: %v", ref, serr))
				continue
			}
			credRefMap[ref] = v1Ref
			report.CredentialsImported++
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return report, err
		}
		rows.Close()
	}

	if hasTable(ctx, legDB, "vps_assets") {
		rows, err := legDB.QueryContext(ctx, `
SELECT id, name, host, port, username, auth_cred_ref, host_key_fp, provider, region,
       line_tags, role, monthly_bw_gb, used_bw_gb, expire_date, status, last_latency_ms,
       system_snapshot, notes
FROM vps_assets`)
		if err != nil {
			return report, fmt.Errorf("query legacy vps_assets: %w", err)
		}
		for rows.Next() {
			var (
				idNull, nameNull, hostNull, usernameNull, authCredRefNull sql.NullString
				hostKeyFPNull, providerNull, regionNull, lineTagsNull     sql.NullString
				roleNull, expireDateNull, statusNull, sysSnapNull         sql.NullString
				notesNull                                                 sql.NullString
				portNull, lastLatencyMsNull                               sql.NullInt64
				monthlyBwNull, usedBwNull                                 sql.NullFloat64
			)
			if err := rows.Scan(
				&idNull, &nameNull, &hostNull, &portNull, &usernameNull, &authCredRefNull, &hostKeyFPNull, &providerNull, &regionNull,
				&lineTagsNull, &roleNull, &monthlyBwNull, &usedBwNull, &expireDateNull, &statusNull, &lastLatencyMsNull,
				&sysSnapNull, &notesNull,
			); err != nil {
				rows.Close()
				return report, fmt.Errorf("scan legacy vps_asset: %w", err)
			}

			id := strings.TrimSpace(idNull.String)
			if id == "" {
				continue
			}
			port := int(portNull.Int64)
			if !portNull.Valid || port <= 0 {
				port = 22
			}
			mappedCred := credRefMap[authCredRefNull.String]
			rec := HostRecord{
				ID:          strings.ToValidUTF8(id, "?"),
				Name:        strings.ToValidUTF8(nameNull.String, "?"),
				Host:        strings.ToValidUTF8(hostNull.String, "?"),
				Port:        port,
				Username:    strings.ToValidUTF8(usernameNull.String, "?"),
				CredRef:     mappedCred,
				HostKeyFP:   strings.ToValidUTF8(hostKeyFPNull.String, "?"),
				TagsJSON:    defaultIfEmpty(strings.ToValidUTF8(lineTagsNull.String, "?"), "[]"),
				Role:        defaultIfEmpty(strings.ToValidUTF8(roleNull.String, "?"), "general"),
				Provider:    strings.ToValidUTF8(providerNull.String, "?"),
				Region:      strings.ToValidUTF8(regionNull.String, "?"),
				ExpireDate:  strings.ToValidUTF8(expireDateNull.String, "?"),
				MonthlyBwGB: monthlyBwNull.Float64,
				UsedBwGB:    usedBwNull.Float64,
				Status:      defaultIfEmpty(strings.ToValidUTF8(statusNull.String, "?"), "unknown"),
				LastRTTMs:   int(lastLatencyMsNull.Int64),
				FactsJSON:   defaultIfEmpty(strings.ToValidUTF8(sysSnapNull.String, "?"), "{}"),
				Notes:       strings.ToValidUTF8(notesNull.String, "?"),
				LegacyID:    strings.ToValidUTF8(id, "?"),
			}
			if err := st.UpsertHost(ctx, rec); err != nil {
				rows.Close()
				return report, fmt.Errorf("upsert imported host %s: %w", rec.ID, err)
			}
			if mappedCred != "" {
				_ = v.BindReference(ctx, mappedCred, "host", rec.ID, "credRef")
			}
			report.HostsImported++
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return report, err
		}
		rows.Close()
	}

	return report, nil
}

func hasTable(ctx context.Context, db *sql.DB, table string) bool {
	var count int
	err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&count)
	return err == nil && count > 0
}

func legacyRefToVaultRef(legacyRef, kind string) string {
	scope := vault.ScopeGeneric
	switch kind {
	case vault.KindSSHPassword, vault.KindSSHPrivateKey:
		scope = vault.ScopeSSH
	case vault.KindLLMAPIKey, vault.KindWebshareKey:
		scope = vault.ScopeProviders
	case vault.KindProbeSecret:
		scope = vault.ScopeScripts
	}
	clean := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			return r
		}
		return '_'
	}, legacyRef)
	clean = strings.Trim(clean, "._")
	if clean == "" {
		clean = "legacy"
	}
	return fmt.Sprintf("vault://%s/legacy_%s", scope, clean)
}

func defaultIfEmpty(s, fallback string) string {
	if strings.TrimSpace(s) == "" {
		return fallback
	}
	return s
}
