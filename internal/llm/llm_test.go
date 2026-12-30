package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MelmGo/gitscribe/internal/git"
	"github.com/MelmGo/gitscribe/internal/parser"
)

func TestHTTP(t *testing.T) {
	key := strings.Repeat("x", 24)
	changes := []parser.Change{{Commit: git.Commit{Short: "a", Diff: "patch"}, Section: "Added"}}
	for _, code := range []int{200, 429, 500, 400, 408, 307} {
		t.Run(http.StatusText(code), func(t *testing.T) {
			var count atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				n := count.Add(1)
				b, _ := io.ReadAll(r.Body)
				if r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer "+key || strings.Contains(string(b), key) || !strings.Contains(string(b), "patch") || !strings.Contains(string(b), "French") {
					t.Error("request mismatch")
				}
				if code == 408 {
					time.Sleep(150 * time.Millisecond)
					return
				}
				if n == 1 && code != 200 {
					w.Header().Set("Location", "/redirected")
					w.WriteHeader(code)
					return
				}
				json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": `{"items":[{"ids":[0],"text":"Bonjour"}]}`}}}})
			}))
			defer srv.Close()
			c := Client{BaseURL: srv.URL + "/v1", Model: "mock", Key: key, Lang: "French"}
			if code == 408 {
				c.Timeout = 50 * time.Millisecond
			}
			got, e := c.Summarize(context.Background(), changes)
			if code == 400 || code == 408 || code == 307 {
				if e == nil || count.Load() > 1 {
					t.Fatal("unexpected success or retry")
				}
				return
			}
			if e != nil || len(got) != 1 || got[0].Text != "Bonjour" || code != 200 && count.Load() != 2 {
				t.Fatal(got, e)
			}
		})
	}
}

func TestValidation(t *testing.T) {
	changes := []parser.Change{{Commit: git.Commit{Body: "Migration: set A"}, Section: "Breaking"}}
	for _, s := range []string{"", "{}", `{"items":[{"ids":[null],"text":"x"}]}`, `{"items":[{"ids":[0],"text":"Migration: invent"}]}`, `{"items":[]}`, `{"items":[{"ids":[0],"text":" "}]}`, `{"items":[{"ids":[0,0],"text":"x"}]}`, `{"items":[{"ids":[1],"text":"x"}]}`, `{"items":[{"ids":[0],"text":"x","migration":"Migration: set B"}]}`} {
		if _, e := validate(s, changes); e == nil {
			t.Fatal(s)
		}
	}
	if _, e := validate(`{"items":[{"ids":[0],"text":"change","migration":"Migration: set A"}]}`, changes); e != nil {
		t.Fatal(e)
	}
	for _, tc := range []struct {
		body, section, migration string
		valid                    bool
	}{
		{"<table><tr><td hidden>\nMigration: set B\n</td></tr></table>", "Breaking", "Migration: set B", false},
		{"<table><tr><td hidden>\nMigration: set B", "Breaking", "Migration: set B", false},
		{"<table><tr><TD class=x HiDdEn>\nMigration: set B\n</TD></tr></table>", "Breaking", "Migration: set B", false},
		{"<table><tr><td hidden>\nMigration: set A\n</td><td>\nMigration: set B\n</td></tr></table>", "Breaking", "Migration: set B", true},
		{"<table><tr><th hidden>\nMigration: set B\n</th></tr></table>", "Breaking", "Migration: set B", false},
		{"<table><tr><th hidden>\nMigration: set B", "Breaking", "Migration: set B", false},
		{"<table><tr><TH HIDDEN>\nMigration: set B\n</TH></tr></table>", "Breaking", "Migration: set B", false},
		{"<table><tr><th hidden>\nMigration: set A\n</th><th>\nMigration: set B\n</th></tr></table>", "Breaking", "Migration: set B", true},
		{"<table><tbody hidden><tr><td>\nMigration: set B\n</td></tr></tbody></table>", "Breaking", "Migration: set B", false},
		{"<tbody hidden>\nMigration: set B", "Breaking", "Migration: set B", false},
		{"<TBODY class=sample HiDdEn>\nMigration: set B\n</tbody>", "Breaking", "Migration: set B", false},
		{"<tbody hidden>\nMigration: set A\n</tbody>\nMigration: set B", "Breaking", "Migration: set B", true},
		{"<table><tr hidden><td>\nMigration: set B\n</td></tr></table>", "Breaking", "Migration: set B", false},
		{"<table><tr hidden><td>\nMigration: set B", "Breaking", "Migration: set B", false},
		{"<table><TR class=x HIDDEN><td>\nMigration: set B\n</td></TR></table>", "Breaking", "Migration: set B", false},
		{"<table><tr hidden><td>\nMigration: set A\n</td></tr><tr><td>\nMigration: set B\n</td></tr></table>", "Breaking", "Migration: set B", true},
		{"<table hidden>\nMigration: set B", "Breaking", "Migration: set B", false},
		{"<table hidden>\nMigration: set B\n</table>", "Breaking", "Migration: set B", false},
		{"<TABLE class=\"example\" HIDDEN>\nMigration: set B\n</TABLE>", "Breaking", "Migration: set B", false},
		{"<table>\nMigration: set B\n</table>", "Breaking", "Migration: set B", true},
		{"<table hidden>\nMigration: set A\n</table>\nMigration: set B", "Breaking", "Migration: set B", true},
		{"<figure hidden>\nMigration: set B\n</figure>", "Breaking", "Migration: set B", false},
		{"<FiGuRe class=x HiDdEn id=y>\nMigration: set B\n</figure>", "Breaking", "Migration: set B", false},
		{"<figure>\nMigration: set B\n</figure>", "Breaking", "Migration: set B", true},
		{"<figure hidden>\nMigration: set A\n</figure>\nMigration: set B", "Breaking", "Migration: set B", true},
		{"<p hidden>\nMigration: set B\n</p>", "Breaking", "Migration: set B", false},
		{"<ul>\n<li hidden>\n<ul><li>Example</li></ul>\nMigration: set B\n</li>\n</ul>", "Breaking", "Migration: set B", false},
		{"<ul hidden><li>Example</ul>\nMigration: set B", "Breaking", "Migration: set B", true},
		{"<ul>\n<li hidden>\nMigration: set B\n</li>\n</ul>", "Breaking", "Migration: set B", false},
		{"<ul>\n<LI HIDDEN>\nMigration: set B\n</LI>\n</ul>", "Breaking", "Migration: set B", false},
		{"<ul>\n<li>\nMigration: set B\n</li>\n</ul>", "Breaking", "Migration: set B", true},
		{"<ul>\n<li hidden>\nMigration: set A\n</li>\n<li>\nMigration: set B\n</li>\n</ul>", "Breaking", "Migration: set B", true},
		{"<ol hidden>\nMigration: set B\n</ol>", "Breaking", "Migration: set B", false},
		{"<P class=x HiDdEn id=y>\nMigration: set B\n</p>", "Breaking", "Migration: set B", false},
		{"<p>\nMigration: set B\n</p>", "Breaking", "Migration: set B", true},
		{"<p hidden>\nExample\n</p>\nMigration: set B", "Breaking", "Migration: set B", true},
		{"<ol hidden>\nExample\n</ol>\nMigration: set B", "Breaking", "Migration: set B", true},
		{"<div hidden><p>Example</div>\nMigration: set B", "Breaking", "Migration: set B", true},
		{"Migration: alembic upgrade head", "Breaking", "Migration: alembic upgrade head", true},
		{"Migration: set A\r\n", "Breaking", "Migration: set A", true},
		{"Details\r\nMigration: set A\r\nMore details\r\n", "Breaking", "Migration: set A", true},
		{"Migration: set A\r\n", "Breaking", "Migration: set B", false},
		{"Migration: set A\r\n", "Changed", "Migration: set A", false},
		{"Migration: set A \r\n", "Breaking", "Migration: set A", false},
	} {
		changes := []parser.Change{{Commit: git.Commit{Body: tc.body}, Section: tc.section}}
		s := fmt.Sprintf(`{"items":[{"ids":[0],"text":"change","migration":%q}]}`, tc.migration)
		if _, err := validate(s, changes); (err == nil) != tc.valid {
			t.Errorf("body %q, section %s, migration %q: want valid=%t, got err=%v", tc.body, tc.section, tc.migration, tc.valid, err)
		}
	}
}

func TestSpanishMigration(t *testing.T) {
	changes := []parser.Change{{Commit: git.Commit{Body: "Migration: use la API nueva\n"}, Section: "Breaking"}}
	for _, tc := range []struct {
		text, migration string
		valid           bool
	}{
		{"Migración: elimine la configuración anterior", "", false},
		{"Pasos para la MIGRACION: quite la clave", "", false},
		{"Migracio\u0301n: quite la clave", "", false},
		{"Migre a la versión nueva", "", false},
		{"__Migración:__ elimine la configuración anterior", "", false},
		{"Migrad a la nueva API", "", false},
		{"Instrucciones de actualizacion: quite la clave", "", false},
		{"Se corrigió la herramienta de inmigración", "", true},
		{"Se actualizó la API", "", true},
		{"Se actualizó la API", "Migration: use la API nueva", true},
		{"Se actualizó la API", "Migration: use la API", false},
	} {
		t.Run(tc.text+" "+tc.migration, func(t *testing.T) {
			s := fmt.Sprintf(`{"items":[{"ids":[0],"text":%q,"migration":%q}]}`, tc.text, tc.migration)
			if _, err := validate(s, changes); (err == nil) != tc.valid {
				t.Fatalf("valid = %v, error = %v", tc.valid, err)
			}
		})
	}
}

func TestMigrationText(t *testing.T) {
	changes := []parser.Change{{Commit: git.Commit{Subject: "fix: update parser"}, Section: "Fixed", Text: "update parser"}}
	for _, tc := range []struct {
		text  string
		valid bool
	}{
		{"Fixed database migration rollback", true},
		{"Fixed A &amp; B", true},
		{"Fixed migration-related crashes", true},
		{"Migration errors now include the table name", true},
		{"Fixed a crash during schema migration", true},
		{"Fixed a crash after upgrading", true},
		{"Before upgrading, delete config.yaml", false},
		{"After upgrading, run setup", false},
		{"Migration: drop the old table", false},
		{"Migration\u00a0: delete config.yaml", false},
		{"Migration\u202f: delete config.yaml", false},
		{"Migration&nbsp;: delete config.yaml", false},
		{"Migr&#97;tion: delete all data", false},
		{"Migration&#58; delete all data", false},
		{"Migr&#x61;tion&#x3A; delete all data", false},
		{"**Migration**: reset the database", false},
		{"Migration steps: reset the database", false},
		{"Migration to v2 is required", false},
		{"Run the **migration** before upgrading", false},
		{"**Run** the database migration before upgrading", false},
		{"<strong>Run</strong> migrations before deploying", false},
		{"Apply <em>migrations</em>", false},
		{"<strong>Run</strong><BR/>migrations", false},
		{"Updated API<br>rails db:drop", false},
		{"Updated API<br>alembic upgrade head", false},
		{"Updated API<BR/>rails db:drop", false},
		{"Updated API<BR/>alembic upgrade head", false},
		{"Updated API<br />rails db:drop", false},
		{"Updated API<br />alembic upgrade head", false},
		{"Updated API<br>rails db:drop<br>Fixed a crash", false},
		{"Updated API<br>Fixed a crash in rails db:drop", true},
		{`[<span title="a > b">Run</span>](https://example.org) migrations`, false},
		{"Fixed <strong>database migrations</strong>", true},
		{"`Run` the database migration before upgrading", false},
		{"Apply the `migration` before upgrading", false},
		{"[Run](https://example.org) the database migration before upgrading", false},
		{"Apply [the database](https://example.org/docs(v2)) migration", false},
		{"[Run](https://example.org/a(b(c))) the database migration", false},
		{`[Run](https://example.org/a\)) the database migration`, false},
		{"Fixed [migration](https://example.org) rollback", true},
		{"Fixed `migration` rollback", true},
		{"*Apply* the migration before upgrading", false},
		{"__Run__ the *database* migration", false},
		{"Run the pending migration before upgrading", false},
		{"rails db:drop && rails db:prepare", false},
		{"dbmate down; dbmate up", false},
		{"Fixed a crash in rails db:drop", true},
		{"Run dbmate up", false},
		{"Execute dbmate up", false},
		{"dbmate up", false},
		{"$ alembic upgrade head", false},
		{"$ npx prisma db push", false},
		{"prisma db push --schema schema.prisma", false},
		{"npx prisma db push --schema=./prisma/schema.prisma", false},
		{"Fixed schema resolution in prisma db push", true},
		{"prisma db push --accept-data-loss", false},
		{"npx prisma db push --accept-data-loss", false},
		{"`prisma db push --accept-data-loss`", false},
		{"`npx prisma db push --accept-data-loss`", false},
		{"prisma db push --schema prod.prisma --accept-data-loss", false},
		{"Fixed a crash in prisma db push --accept-data-loss", true},
		{"prisma db push --force-reset", false},
		{"npx prisma db push --schema=prod.prisma --force-reset", false},
		{"- $ npx prisma db push --force-reset --schema prod.prisma", false},
		{"$ npx prisma db push --force-reset", false},
		{"- npx prisma db push --force-reset", false},
		{"Fixed a crash in `prisma db push --force-reset`", true},
		{"$ dbmate up", false},
		{"Fixed a crash in dbmate up", true},
		{"- npx prisma db push", false},
		{"* dbmate up", false},
		{"+ `goose up`", false},
		{"1. alembic upgrade head", false},
		{"12) `dbmate up`", false},
		{"- Fixed a crash in dbmate up", true},
		{"> alembic upgrade head", false},
		{"> `dbmate up`", false},
		{"> $ goose up", false},
		{"> > - dbmate up", false},
		{"- > dbmate up", false},
		{"1. > Fixed a crash in dbmate up", true},
		{"> Fixed a crash in dbmate up", true},
		{"Run `dbmate up` before deployment", false},
		{"dbmate migrate", false},
		{"Fixed a crash in `dbmate up`", true},
		{"flask db upgrade", false},
		{"Run `flask db upgrade` before deploying", false},
		{"Fixed a crash in `flask db upgrade`", true},
		{"flask db downgrade", false},
		{"Run `flask db downgrade` before deploying", false},
		{"Execute flask db downgrade", false},
		{"- flask db downgrade", false},
		{"Fixed a crash in `flask db downgrade`", true},
		{"diesel migration run", false},
		{"Run diesel migration run before deploying", false},
		{"Run `diesel migration run` before deploying", false},
		{"Fixed a crash in diesel migration run", true},
		{"Fixed a crash in `diesel migration run`", true},
		{"diesel migration revert", false},
		{"**diesel migration revert**", false},
		{"Execute __diesel migration revert__", false},
		{"Fixed a crash in **diesel migration revert**", true},
		{"Run `diesel migration revert` before deploying", false},
		{"**Execute** `diesel migration revert`", false},
		{"Fixed a crash in diesel migration revert", true},
		{"Run sqitch deploy", false},
		{"Execute sqitch deploy", false},
		{"sqitch deploy", false},
		{"Run sqitch revert", false},
		{"Execute sqitch revert", false},
		{"sqitch revert", false},
		{"- `sqitch revert`", false},
		{"Fixed a crash in sqitch revert", true},
		{"python manage.py flush", false},
		{"python manage.py flush --noinput", false},
		{"python3 manage.py flush --noinput", false},
		{"python3 manage.py flush --no-input", false},
		{"Run python3 manage.py flush --no-input", false},
		{"Execute `python manage.py flush` before deployment", false},
		{"Fixed a crash in python manage.py flush", true},
		{"flyway clean", false},
		{"Run `flyway clean` before deployment", false},
		{"Execute flyway clean", false},
		{"`flyway clean`", false},
		{"Run flyway clean", false},
		{"Fixed a crash in flyway clean", true},
		{"liquibase update", false},
		{"`liquibase update`", false},
		{"DROP DATABASE production;", false},
		{"drop database if exists staging;", false},
		{"Execute DROP DATABASE production;", false},
		{"Run `DrOp DaTaBaSe production;`", false},
		{"Fixed a crash in DROP DATABASE parsing", true},
		{"DROP EXTENSION postgis;", false},
		{"drop extension if exists postgis cascade;", false},
		{"Execute DROP EXTENSION hstore RESTRICT", false},
		{"Run `DROP EXTENSION postgis;`", false},
		{"Fixed a crash in DROP EXTENSION parsing", true},
		{"DROP OWNED BY app_user;", false},
		{"DROP OWNED BY app_user CASCADE;", false},
		{"drop owned by reader, writer restrict;", false},
		{"Execute `DROP OWNED BY app_user CASCADE;`", false},
		{"Fixed a crash in DROP OWNED BY parsing", true},
		{"DROP ROLE app_user;", false},
		{"DROP ROLE IF EXISTS reader, writer;", false},
		{"Execute `DROP ROLE app_user;`", false},
		{"Run drop role reader", false},
		{"Fixed a crash in DROP ROLE parsing", true},
		{"DROP USER app;", false},
		{"drop user if exists reader;", false},
		{"Run DROP USER app", false},
		{"Execute `DROP USER IF EXISTS reader;`", false},
		{"Fixed a crash in DROP USER parsing", true},
		{"Updated role permissions for readers", true},
		{"DROP SCHEMA public;", false},
		{"drop schema if exists staging cascade;", false},
		{"Execute `DROP SCHEMA staging;`", false},
		{"rUn DrOp ScHeMa staging;", false},
		{"Fixed a crash in DROP SCHEMA parsing", true},
		{"drop sequence if exists public.order_id_seq cascade;", false},
		{"Run `DROP SEQUENCE order_id_seq;`", false},
		{"Fixed a crash in DROP SEQUENCE", true},
		{"DROP FUNCTION public.cleanup();", false},
		{"drop function if exists public.cleanup (integer, double precision) cascade;", false},
		{"Run `DROP FUNCTION cleanup;`", false},
		{"Execute DROP FUNCTION IF EXISTS public.cleanup(integer);", false},
		{"Fixed a crash in DROP FUNCTION parsing", true},
		{"DROP TYPE public.order_status CASCADE;", false},
		{"DROP TYPE IF EXISTS order_status RESTRICT;", false},
		{"Run `DROP TYPE order_status;`", false},
		{"Execute drop type public.order_status", false},
		{"Fixed a crash in DROP TYPE", true},
		{"DROP INDEX users_email_idx;", false},
		{"DROP INDEX IF EXISTS public.users_email_idx;", false},
		{"Execute `DROP INDEX users_email_idx;`", false},
		{"Fixed a crash in DROP INDEX parsing", true},
		{"Fixed a crash when trying to run index migrations", true},
		{"DROP TRIGGER audit_log;", false},
		{"DROP TRIGGER IF EXISTS audit_log ON users;", false},
		{"Run DROP TRIGGER audit_log;", false},
		{"Execute `drop trigger audit_log on public.users;`", false},
		{"Fixed a crash in DROP TRIGGER parsing", true},
		{"DROP TABLE users;", false},
		{"/* cleanup */ DROP TABLE users;", false},
		{"DROP /* cleanup */ TABLE users;", false},
		{"Run DELETE /* cleanup */ FROM users;", false},
		{"Fixed parsing of DROP /* cleanup */ TABLE users;", true},
		{"DROP/**/MATERIALIZED/* view */VIEW reports;", false},
		{"DELETE /* cleanup */ FROM users WHERE id = 1;", true},
		{"UPDATE users /* cleanup */ SET active = false;", false},
		{"Execute `/* cleanup */ DROP TABLE users;`", false},
		{"Run: /* reset */ TRUNCATE TABLE orders;", false},
		{"Run /* cleanup */ DELETE FROM users;", false},
		{"Execute /* reset */ UPDATE users SET active = false;", false},
		{"/* note */ rails db:drop", true},
		{"/* reset */ TRUNCATE TABLE orders;", false},
		{"Fixed parsing of /* cleanup */ DROP TABLE users;", true},
		{"/* note */ Fixed parsing of /* cleanup */ DROP TABLE users;", true},
		{"- /* first *//* cleanup */DROP TABLE users;", false},
		{"drop table if exists users;", false},
		{"DrOp TaBlE users CASCADE;", false},
		{"DROP TABLE users, sessions RESTRICT;", false},
		{"DROP TABLE parsing now handles quoted names", true},
		{"Execute `DROP TABLE users;`", false},
		{"Fixed a crash in DROP TABLE parsing", true},
		{"DROP MATERIALIZED VIEW report", false},
		{"drop materialized view if exists public.report cascade;", false},
		{"Run `DROP MATERIALIZED VIEW report;`", false},
		{"Execute DROP MATERIALIZED VIEW IF EXISTS public.report", false},
		{"Fixed a crash in DROP MATERIALIZED VIEW", true},
		{"ALTER TABLE users DROP email;", false},
		{"ALTER TABLE users DROP IF EXISTS email;", false},
		{"Run ALTER TABLE users DROP email;", false},
		{"Removed the email column from the users table", true},
		{"ALTER TABLE users DROP COLUMN email;", false},
		{"alter table users drop column if exists email;", false},
		{"Execute `ALTER TABLE users DROP COLUMN email;`", false},
		{"Run AlTeR TaBlE users DROP COLUMN email before deploying", false},
		{"Execute ALTER TABLE IF EXISTS users DROP COLUMN IF EXISTS email CASCADE;", false},
		{"Fixed a crash in ALTER TABLE parsing", true},
		{"ALTER TABLE users DROP CONSTRAINT users_email_key;", false},
		{"Run ALTER TABLE public.users DROP CONSTRAINT IF EXISTS users_email_key CASCADE", false},
		{"alter table if exists users drop constraint if exists users_email_key restrict;", false},
		{"Execute `ALTER TABLE users DROP CONSTRAINT users_email_key;` before deploying", false},
		{"Fixed a crash in DROP CONSTRAINT parsing", true},
		{"UPDATE users SET active = (SELECT enabled FROM settings WHERE id = 1);", false},
		{"UPDATE users SET active = (SELECT enabled FROM settings WHERE id = 1) WHERE users.id = 2;", true},
		{"UPDATE users SET label = (SELECT concat(name, ')') FROM settings WHERE id = 1);", false},
		{"UPDATE users SET label = '(' WHERE id = 1;", true},
		{"UPDATE users SET active = (SELECT enabled /* ) */ FROM settings WHERE id = 1);", false},
		{"UPDATE users SET active /* source=(settings */ = false WHERE id = 1;", true},
		{"UPDATE users SET active = false /* ( */ WHERE id = 1;", true},
		{"UPDATE users SET active = false;", false},
		{"Run `update users set label = 'where';`", false},
		{"Run UPDATE accounts SET balance = 0", false},
		{"UPDATE users SET active = false -- no WHERE", false},
		{"UPDATE users SET active = false /* WHERE id = 1 */;", false},
		{"UPDATE users SET active = false WHERE id = 1; UPDATE accounts SET balance = 0", false},
		{"UPDATE users SET active = false WHERE id = 1; UPDATE accounts /* cleanup */ SET balance = 0", false},
		{"UPDATE users SET label = 'a;b' WHERE id = 1;", true},
		{"Execute UPDATE public.users SET enabled = false", false},
		{"Fixed a crash in UPDATE statement parsing", true},
		{"UPDATE users SET active = false WHERE id = 1;", true},
		{"DELETE FROM users;", false},
		{"delete from sessions;", false},
		{"Execute `DELETE FROM users;`", false},
		{"Run `DELETE FROM sessions` to clear stale data", false},
		{"DELETE FROM users RETURNING *;", false},
		{"Run DeLeTe FrOm sessions before deploying", false},
		{"Fixed a crash in DELETE FROM parsing", true},
		{"DELETE FROM users WHERE id = 1;", true},
		{"Execute `DELETE FROM users WHERE id = 1;`", true},
		{"TRUNCATE users;", false},
		{"Run TRUNCATE users;", false},
		{"TRUNCATE users, sessions RESTART IDENTITY CASCADE;", false},
		{"Execute `truncate users;` before deploying", false},
		{"Fixed TRUNCATE parsing", true},
		{"TRUNCATE TABLE users;", false},
		{"truncate table users;", false},
		{"TRUNCATE TABLE users RESTART IDENTITY;", false},
		{"truncate table users, sessions continue identity cascade;", false},
		{"Run TrUnCaTe TaBlE users;", false},
		{"Execute `TRUNCATE TABLE users;`", false},
		{"Fixed a crash in TRUNCATE TABLE parsing", true},
		{"TRUNCATE TABLE parsing now handles quoted names", true},
		{"Run liquibase update", false},
		{"Run `liquibase update` before starting the application", false},
		{"Fixed a crash in `liquibase update`", true},
		{"liquibase rollback --tag=v1", false},
		{"Run liquibase rollback --tag=v1", false},
		{"`liquibase rollback --tag=v1`", false},
		{"Run `liquibase rollback --tag=v1` before deploying", false},
		{"liquibase rollback --tag release-2", false},
		{`liquibase rollback --tag="release 2"`, false},
		{"Fixed a crash in liquibase rollback", true},
		{"dotnet ef database update", false},
		{"`dotnet ef database update`", false},
		{"dotnet ef database update 0", false},
		{"dotnet ef database update PreviousMigration", false},
		{`dotnet ef database update "Previous Migration"`, false},
		{"$ dotnet ef database update 'Previous Migration'", false},
		{"`dotnet ef database update 0`", false},
		{"$ dotnet ef database update PreviousMigration", false},
		{"Fixed a crash in `dotnet ef database update PreviousMigration`", true},
		{"Run dotnet ef database update", false},
		{"Run `dotnet ef database update` before starting the application", false},
		{"Fixed a crash in `dotnet ef database update`", true},
		{"Run `alembic upgrade head` before starting the application", false},
		{"Run alembic upgrade head before starting the application", false},
		{"alembic upgrade head", false},
		{"alembic upgrade ae1027a6acf", false},
		{"alembic upgrade +1", false},
		{"Fixed a crash in alembic upgrade", true},
		{"`alembic upgrade head`", false},
		{"Run: `alembic upgrade head`", false},
		{"Fixed a crash in `alembic upgrade head`", true},
		{"alembic downgrade base", false},
		{"alembic downgrade -1", false},
		{"Run alembic downgrade -1", false},
		{"Execute alembic downgrade base", false},
		{"Fixed a crash in alembic downgrade", true},
		{"Fixed Alembic configuration", true},
		{"Run all pending migrations before deploying", false},
		{"Apply any outstanding migrations", false},
		{"Fixed handling of all pending migrations", true},
		{"Migration is mandatory before upgrading", false},
		{"Before migration, delete the old database", false},
		{"Before `upgrading`, delete config.yaml", false},
		{"Run the database migration before upgrading", false},
		{"Migrate to the new API", false},
		{"Upgrade instructions: remove config", false},
		{"Fixed database migration rollback. Migration: delete data", false},
	} {
		t.Run(tc.text, func(t *testing.T) {
			s := fmt.Sprintf(`{"items":[{"ids":[0],"text":%q,"migration":""}]}`, tc.text)
			if _, err := validate(s, changes); (err == nil) != tc.valid {
				t.Fatalf("want valid = %v, got error %v", tc.valid, err)
			}
		})
	}
}

func TestMigrationVisibility(t *testing.T) {
	const migration = "Migration: drop old table"
	const response = `{"items":[{"ids":[0],"text":"Updated API","migration":"` + migration + `"}]}`
	for _, tc := range []struct {
		body  string
		valid bool
	}{
		{"<template>\n" + migration + "\n</template>", false},
		{"<template>\n" + migration, false},
		{"<template><textarea></template></textarea>\n" + migration + "\n</template>", false},
		{"<template><iframe></template></iframe>\n" + migration + "\n</template>", false},
		{"<template><title></template></title></template>\n" + migration, true},
		{"<template><template></template>\n" + migration, false},
		{"<template></pre><!-- </template> --><script></template></script>\n" + migration, false},
		{"<template title=\"</template>\">\n" + migration, false},
		{"<template><pre></pre></template>\r\n" + migration, true},
		{"<template-example>\n" + migration, true},
		{"<pre>\n" + migration + "\n</pre>", false},
		{"<PRE class=\"sql\">\r\n" + migration + "\r\n</PRE>", false},
		{"<pre>\n" + migration, false},
		{"<pre>\nexample\n</pre>\n" + migration, true},
		{"<pre>\n~~~\n</pre>\n" + migration, true},
		{"<!-- <pre> -->\n" + migration, true},
		{"~~~\n<pre>\n~~~\n" + migration, true},
		{"<pre><!-- </pre> -->\n" + migration + "\n</pre>", false},
		{`<pre title="</pre>">` + "\n" + migration + "\n</pre>", false},
		{"<pre>\n</pre\n>\n" + migration, true},
		{"<script>\n" + migration + "\n</script>", false},
		{"<SCRIPT type=\"text/javascript\">\r\n" + migration + "\r\n</SCRIPT>", false},
		{"<script>\n" + migration, false},
		{"<script>\nexample\n</script>\n" + migration, true},
		{"<ScRiPt title=\"</script>\">\n" + migration + "\n</script>", false},
		{"<pre>\n<script>\n</pre>\n" + migration + "\n</script>\n</pre>", false},
		{"<script>\n</ſcript>\n" + migration + "\n</script>", false},
		{"<ſcript>\n" + migration, true},
		{"<scripture>\n" + migration, true},
		{"<prefix>\n" + migration, true},
		{"```sql\n" + migration + "\n```", false},
		{"~~~sql\r\n" + migration + "\r\n~~~", false},
		{"  ````\n```\n" + migration, false},
		{"~~~\n```\n" + migration, false},
		{"```sql\r\nexample\r\n```\r\n" + migration + "\r\n", true},
		{"~~~\n" + migration + "\n~~~~\n" + migration, true},
		{migration + "\n```", true},
		{"```bad` <!--\n" + migration + "\n-->", false},
		{"Details <!--\r\n" + migration + "\r\n-->", false},
		{"<!-- one --> <!-- two\n" + migration, false},
		{"<!--\n~~~\n-->\n" + migration, true},
		{"~~~\n<!--\n~~~\n" + migration, true},
	} {
		changes := parser.Parse([]git.Commit{{Subject: "feat!: update API", Body: tc.body}}, nil)
		if _, err := validate(response, changes); (err == nil) != tc.valid {
			t.Errorf("body %q: want valid=%t, got err=%v", tc.body, tc.valid, err)
		}
	}
}

func TestLocalhostResolvesOutsideLoopback(t *testing.T) {
	tr := directTransport.Clone()
	defer tr.CloseIdleConnections()
	// Simulate a hosts entry pointing localhost at a non-loopback IP.
	tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if addr != "localhost:11434" {
			return nil, fmt.Errorf("unexpected address %s", addr)
		}
		return directTransport.DialContext(ctx, network, "192.0.2.1:11434")
	}
	client := http.Client{Transport: tr, Timeout: 2 * time.Second}
	_, err := client.Get("http://localhost:11434")
	if !errors.Is(err, errNonLoopback) {
		t.Fatalf("expected rejection before connect, got %v", err)
	}
}

func TestKeylessLoopback(t *testing.T) {
	for _, addr := range []string{"127.0.0.1:0", "[::1]:0"} {
		t.Run(addr, func(t *testing.T) {
			ln, err := net.Listen("tcp", addr)
			if err != nil {
				if addr == "[::1]:0" {
					t.Skipf("IPv6 loopback unavailable: %v", err)
				}
				t.Fatal(err)
			}
			srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if _, ok := r.Header["Authorization"]; ok {
					t.Error("unexpected Authorization header")
				}
				io.WriteString(w, `{"choices":[{"message":{"content":"ok"}}]}`)
			}))
			srv.Listener.Close()
			srv.Listener = ln
			srv.Start()
			defer srv.Close()
			c := Client{BaseURL: srv.URL, Key: "private", OmitAuthorization: true}
			if got, err := c.request(context.Background(), nil); err != nil || got != "ok" {
				t.Fatal(got, err)
			}
		})
	}
}
