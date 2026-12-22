# HomeCore Accounting

The module listens on port 8086 and embeds its UI, migrations and annual mappings. Run it with the Core proxy and a dedicated, backed-up vault volume writable by UID 10001. The database role needs schema creation privileges on first run. Start with `DATABASE_URL`, `NATS_URL`, `CORE_URL`, `FINANCE_URL`, `MAIL_URL`, `HOMECORE_INTERNAL_SECRET` and `ACCOUNTING_VAULT_DIR` (default `/data/accounting-vault`). Keep runtime networking internal. The manifest requests no internet destinations.

The first admin must acknowledge the disclaimer. Complete the business and contact details, IBAN, tax identifiers, founding date and Mail account before issuing invoices. Review the example platform profiles against actual contracts. In gross-plus-fee mode enter the payout after commission and enter the fee separately. Finance amounts without a settled EUR equivalent need manual EUR entry. Mixed-rate documents require review. Check recurring-payment due dates before applying the ten-day rule. Confirm VAT IDs independently. The module checks syntax locally.

Reports support 2025 and 2026. Add and verify a year-specific JSON catalog before booking later years. Review classifications, thresholds, foreign VAT, fixed assets and the generated procedural documentation with the responsible tax professional before filing. The export supplies data for review, with no electronic submission.

## Operations

- Run integrity verification before locking a period and after recovery. Keep externally protected copies of chain heads and ZIP digests. A database administrator with trigger bypass and control of the storage could rewrite local evidence.
- Back up PostgreSQL and the original files together. Keep the ZIP SHA-256 from the response header `X-HomeCore-Z3-SHA256` separately. Restoring a ZIP alone cannot restore the database. Core owns the uninstall confirmation and purge guard.
- The unmodified GDPdU 1.1 DTD comes from the [HSC distribution archive](https://download.hsc-software.de/HSCLohnCommon/gdpdu-01-08-2002.dtd). Its SHA-256 is `e93a716e8e022b8624b02f12b805f67c25e3fdd40fe422036f2abbea464e0b76`.
- Invoice handling uses speedata/einvoice, shopspring/decimal, speedata/pdfdisassembler, boxesandglue and the Go Regular font from x/image. All run locally. Signed user sessions require the admin role. Assistant execution requires a signed scoped Core assistant claim and a consent reference.

## Verification

Run the following inside this module with `GOWORK=off` before workspace registration. Set `ACCOUNTING_TEST_URL` to a disposable PostgreSQL 17 instance with permission to create test databases and `ACCOUNTING_TEST_NATS` to an isolated JetStream instance with no HOMECORE stream. Integration tests skip missing services. Install xmllint for DTD validation. Optionally set `ACCOUNTING_VALIDATOR_DIR` to an existing scratch directory to retain the sample UBL, embedded CII and PDF files for KoSIT and veraPDF.

```sh
go mod tidy
go vet ./...
go build -mod=readonly ./...
go test -race -v ./...
node --check internal/ui/app.js
```

See [DISCLAIMER.md](DISCLAIMER.md).
