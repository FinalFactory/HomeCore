package z3

import (
	"archive/zip"
	"bytes"
	"context"
	_ "embed"
	"encoding/csv"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/homecore/homecore/modules/accounting"
	"github.com/homecore/homecore/modules/accounting/internal/db"
	"github.com/homecore/homecore/modules/accounting/internal/ledger"
	"github.com/homecore/homecore/modules/accounting/internal/tax"
	"github.com/homecore/homecore/modules/accounting/internal/vault"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed gdpdu-01-08-2002.dtd
var dtd []byte

func Procedure(ctx context.Context, p *pgxpool.Pool, v vault.Vault, modules string) (string, error) {
	var name, owner, addr, city, chart string
	var count int
	if e := p.QueryRow(ctx, `select business_name,owner_name,address,city,skr_chart,(select count(*) from acc.period_locks) from acc.settings`).Scan(&name, &owner, &addr, &city, &chart, &count); e != nil {
		return "", e
	}
	head, e := ledger.Verify(ctx, p, v)
	if e != nil {
		head = "FEHLER – Integrität nicht bestätigt"
	}
	return fmt.Sprintf(`# Verfahrensdokumentation · %s

## Organisation
Verantwortlich ist %s, %s, %s. Kontenrahmen %s.
Systeme und Erreichbarkeit am Prüftag · core.accounting, %s

## Belege und Erfassung
Eingang per Upload oder Mail. Die Originaldatei bleibt unverändert im Archiv %s.
SHA-256 und Dateigröße werden erfasst. Bankdaten aus Finance werden als Entwurf abgeglichen.
Die verantwortliche Person prüft Zuordnung, Steuerart, Zahlungsdatum und Beleg vor Buchung.

## Verarbeitung und Kontrollen
PostgreSQL-Schema acc mit fortlaufendem Journal. Datenbanktrigger sperren Änderungen an gebuchten Sätzen, Originalbelegen und Prüfprotokoll. Korrektur mittels Storno, Ersatz und protokolliertem Grund.
Festschreibung über SHA-256 des Vorgängers, der geordneten Buchungen und der Originalbelege.

## Prüfbericht
%d Festschreibungen. Kettenende und Belegprüfung · %s

## Sicherung und Wiederanlauf
Datenbank und Archiv täglich konsistent sichern, getrennte verschlüsselte Kopie aufbewahren. Wiederherstellung isoliert testen, Integrität prüfen und Ergebnis protokollieren. Z3-Export jährlich mit Prüfsumme sichern.
Belege mindestens 8 Jahre, Bücher, Auswertungen und Verfahrensdokumentation mindestens 10 Jahre vorhalten. Ablaufhemmungen prüfen. Keine automatische Löschung.

## Versionshistorie
%s · 0.1.0 · Stand der automatisierten Dokumentation. Betriebliche Organisation, Zugriffsrechte, Kontrollen und abweichende Abläufe ergänzen und jede Fassung archivieren.

%s`, name, owner, addr, city, chart, modules, v, count, head, time.Now().Format(time.DateOnly), accounting.Disclaimer), nil
}

const scope = `(euer_tax_year=$1 or extract(year from payment_date)=$1 or extract(year from vat_date)=$1) and entry_type<>'draft'`
const docs = `select id,original_filename,mime_type,sha256,'documents/'||vault_rel_path as file,archived_at::date as archive_date from acc.documents where id in
 (select document_id from acc.bookings where ` + scope + ` union select zugferd_doc_id from acc.outgoing_invoices where extract(year from issue_date)=$1 union select xrechnung_doc_id from acc.outgoing_invoices where extract(year from issue_date)=$1) order by id`

var tables = []struct{ name, query string }{
	{"journal", `select id,journal_seq,entry_type,reverses_booking_id,supersedes_booking_id,correction_reason,finance_tx_id,document_id,entity_id,invoice_number,invoice_date,service_date,payment_date,vat_date,euer_tax_year,direction,tax_regime_snapshot,tax_rule,category_code,skr03_code,skr04_code,euer_kennzahl,ustva_kennzahl,description,net_cents,vat_cents,gross_cents,reverse_charge_vat_cents,vorsteuer_cents from acc.bookings where ` + scope + " order by journal_seq"},
	{"accounts", "select distinct category_code,skr03_code,skr04_code,euer_kennzahl from acc.bookings where " + scope + " order by 1,2,3,4"},
	{"entities", "select id,name,kind,country,vat_id,email,address_json::text,mor_mode from acc.entities where id in(select entity_id from acc.bookings where " + scope + " union select entity_id from acc.outgoing_invoices where extract(year from issue_date)=$1) order by id"},
	{"documents", docs},
	{"assets", "select id,name,purchase_booking_id,acquisition_date,net_cents,gross_cents,depreciable_cents,method,useful_life_months,disposal_date from acc.assets where extract(year from acquisition_date)<=$1 and (disposal_date is null or extract(year from disposal_date)>=$1) order by id"},
	{"tax_regimes", "select effective_from,regime,taxation_method,ustva_frequency,notes from acc.tax_regimes where extract(year from effective_from)<=$1 order by effective_from"},
}

func Export(ctx context.Context, q db.Query, v vault.Vault, year int, procedure string, dest io.Writer) error {
	z := zip.NewWriter(dest)
	add := func(name string, b []byte) error {
		w, e := z.Create(name)
		if e == nil {
			_, e = w.Write(b)
		}
		return e
	}
	var index bytes.Buffer
	index.WriteString(`<?xml version="1.0" encoding="UTF-8"?><!DOCTYPE DataSet SYSTEM "gdpdu-01-08-2002.dtd"><DataSet><Version>1.1</Version><Media><Name>HomeCore</Name>`)
	for _, table := range tables {
		rows, e := q.Query(ctx, table.query, pgx.QueryResultFormats{pgx.TextFormatCode}, year)
		if e != nil {
			return e
		}
		if e = writeTable(z, &index, table.name, rows); e != nil {
			return e
		}
	}
	index.WriteString("</Media></DataSet>")
	rows, e := q.Query(ctx, docs, year)
	if e != nil {
		return e
	}
	defer rows.Close()
	for rows.Next() {
		var path, h string
		if e = rows.Scan(nil, nil, nil, &h, &path, nil); e != nil {
			return e
		}
		b, e := v.Read(strings.TrimPrefix(path, "documents/"), h)
		if e != nil {
			return e
		}
		if e = add(path, b); e != nil {
			return e
		}
	}
	if e = rows.Err(); e != nil {
		return e
	}
	for n, b := range map[string][]byte{"index.xml": index.Bytes(), "gdpdu-01-08-2002.dtd": dtd, "README.txt": []byte(fmt.Sprintf("HomeCore Z3 %d · UTF-8 · Semikolon · EUR mit Dezimalkomma · YYYYMMDD\r\n%s", year, accounting.Disclaimer)), "Verfahrensdokumentation.md": []byte(procedure)} {
		if e = add(n, b); e != nil {
			return e
		}
	}
	return z.Close()
}

func writeTable(z *zip.Writer, index *bytes.Buffer, name string, rows pgx.Rows) error {
	defer rows.Close()
	dest, e := z.Create(name + ".csv")
	if e != nil {
		return e
	}
	w := csv.NewWriter(dest)
	w.Comma = ';'
	w.UseCRLF = true
	fmt.Fprintf(index, `<Table><URL>%s.csv</URL><Name>%s</Name><UTF8/><DecimalSymbol>,</DecimalSymbol><DigitGroupingSymbol>.</DigitGroupingSymbol><Range><From>2</From></Range><VariableLength><ColumnDelimiter>;</ColumnDelimiter><RecordDelimiter>&#13;&#10;</RecordDelimiter><TextEncapsulator>"</TextEncapsulator>`, name, name)
	fields := rows.FieldDescriptions()
	header := make([]string, len(fields))
	for n, f := range fields {
		typ := "<AlphaNumeric/>"
		header[n] = f.Name
		if f.DataTypeOID == pgtype.DateOID {
			typ = "<Date><Format>YYYYMMDD</Format></Date>"
		}
		if strings.HasSuffix(f.Name, "_cents") {
			typ = "<Numeric><Accuracy>2</Accuracy></Numeric>"
			header[n] = strings.TrimSuffix(f.Name, "_cents") + "_eur"
		}
		fmt.Fprintf(index, "<VariableColumn><Name>%s</Name>%s</VariableColumn>", header[n], typ)
	}
	index.WriteString("</VariableLength></Table>")
	if e = w.Write(header); e != nil {
		return e
	}
	for rows.Next() {
		vals, e := rows.Values()
		if e != nil {
			return e
		}
		record := make([]string, len(vals))
		for n, x := range vals {
			if x == nil {
				continue
			}
			switch v := x.(type) {
			case time.Time:
				record[n] = v.Format("20060102")
			case int64:
				if strings.HasSuffix(fields[n].Name, "_cents") {
					record[n] = tax.Euros(v)
				} else {
					record[n] = fmt.Sprint(v)
				}
			default:
				record[n] = string(rows.RawValues()[n])
			}
		}
		if e = w.Write(record); e != nil {
			return e
		}
	}
	w.Flush()
	if e = w.Error(); e != nil {
		return e
	}
	return rows.Err()
}
