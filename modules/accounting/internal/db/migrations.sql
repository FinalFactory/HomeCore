CREATE SCHEMA IF NOT EXISTS acc;
CREATE TABLE IF NOT EXISTS acc.settings (
 singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),
 business_name text NOT NULL DEFAULT '', owner_name text NOT NULL DEFAULT '', address text NOT NULL DEFAULT '',
 postcode text DEFAULT '', city text DEFAULT '', email text DEFAULT '', phone text DEFAULT '', mail_account_id text DEFAULT '',
 steuernummer text DEFAULT '', ust_idnr text DEFAULT '', iban_business text DEFAULT '', founding_date date,
 disclaimer_accepted_at timestamptz, invoice_prefix text NOT NULL DEFAULT 'RE', skr_chart text DEFAULT 'SKR03' CHECK(skr_chart IN ('SKR03','SKR04'))
);
INSERT INTO acc.settings DEFAULT VALUES ON CONFLICT DO NOTHING;
CREATE TABLE IF NOT EXISTS acc.tax_regimes (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(), effective_from date UNIQUE NOT NULL,
 regime text NOT NULL CHECK(regime IN ('kleinunternehmer','regelbesteuerung')),
 taxation_method text NOT NULL DEFAULT 'ist' CHECK(taxation_method IN ('ist','soll')),
 ustva_frequency text NOT NULL DEFAULT 'none' CHECK(ustva_frequency IN ('none','monthly','quarterly','annual')),
 notes text,created_at timestamptz DEFAULT now()
);
INSERT INTO acc.tax_regimes(effective_from,regime) VALUES ('1900-01-01','kleinunternehmer') ON CONFLICT DO NOTHING;
CREATE TABLE IF NOT EXISTS acc.entities (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(),pseudonym_code text UNIQUE NOT NULL CHECK(pseudonym_code ~ '^(VENDOR|PERSON|CUSTOMER)_[0-9]+$'),
 kind text NOT NULL CHECK(kind IN ('b2b_company','b2c_private','mor_platform','tax_authority','owner_private')),
 name text NOT NULL,country char(2) NOT NULL CHECK(country ~ '^[A-Z]{2}$'),eu_member boolean NOT NULL,
 vat_id text DEFAULT '',email text DEFAULT '',address_json jsonb DEFAULT '{}',iban text DEFAULT '',w8ben boolean DEFAULT false,
 mor_mode text NOT NULL DEFAULT 'none' CHECK(mor_mode IN ('none','gross_plus_fee','net_wholesale')),
 default_category_code text,created_at timestamptz DEFAULT now()
);
INSERT INTO acc.entities(pseudonym_code,kind,name,country,eu_member,mor_mode) VALUES
 ('VENDOR_0001','mor_platform','Unity','IE',true,'net_wholesale'),
 ('VENDOR_0002','mor_platform','Steam','US',false,'net_wholesale'),
 ('VENDOR_0003','mor_platform','itch.io','US',false,'gross_plus_fee'),
 ('VENDOR_0004','mor_platform','Paddle','GB',false,'net_wholesale'),
 ('VENDOR_0005','mor_platform','Stripe','IE',true,'gross_plus_fee'),
 ('VENDOR_0006','mor_platform','Lemon Squeezy','US',false,'net_wholesale')
ON CONFLICT DO NOTHING;
CREATE TABLE IF NOT EXISTS acc.documents (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(), pseudonym_doc_code text UNIQUE NOT NULL,source text NOT NULL,
 source_mail_id text, original_filename text NOT NULL,mime_type text NOT NULL,format text NOT NULL,
 sha256 char(64) UNIQUE NOT NULL,size_bytes bigint NOT NULL,vault_rel_path text NOT NULL,
 parsed_einvoice_json jsonb, archived_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS acc.period_locks (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(),seq bigserial UNIQUE,period_type text NOT NULL CHECK(period_type IN ('month','quarter','year')),
 period_key text UNIQUE NOT NULL, span daterange NOT NULL,booking_count int NOT NULL,prev_hash char(64) NOT NULL,
 chain_hash char(64) NOT NULL,locked_by text NOT NULL,locked_at timestamptz DEFAULT now()
);
CREATE TABLE IF NOT EXISTS acc.bookings (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(),journal_seq bigint UNIQUE,
 entry_type text NOT NULL CHECK(entry_type IN ('draft','posted','reversal','replacement')),
 reverses_booking_id uuid UNIQUE REFERENCES acc.bookings(id), supersedes_booking_id uuid UNIQUE REFERENCES acc.bookings(id),
 settlement_id uuid REFERENCES acc.bookings(id), correction_reason text, finance_tx_id uuid, finance_tx_snapshot jsonb, document_id uuid REFERENCES acc.documents(id),entity_id uuid REFERENCES acc.entities(id),
 direction text NOT NULL CHECK(direction IN ('income','expense','privateinlage','privatentnahme','vat_payment','asset_afa')),
 invoice_date date NOT NULL,service_date date NOT NULL,payment_date date NOT NULL,vat_date date NOT NULL,euer_tax_year int NOT NULL,
 is_ten_day_rule boolean NOT NULL DEFAULT false, recurring boolean NOT NULL DEFAULT false,
 tax_regime_snapshot text NOT NULL CHECK(tax_regime_snapshot IN ('kleinunternehmer','regelbesteuerung')),
 tax_rule text NOT NULL, rate int NOT NULL,net_cents bigint NOT NULL,vat_cents bigint NOT NULL,gross_cents bigint NOT NULL,
 reverse_charge_vat_cents bigint NOT NULL DEFAULT 0,vorsteuer_cents bigint NOT NULL DEFAULT 0,
 original_currency char(3) DEFAULT 'EUR',original_amount_cents bigint,fx_rate numeric(18,8),
 category_code text NOT NULL,skr03_code text,skr04_code text,euer_kennzahl text,ustva_kennzahl text,
 description text NOT NULL, invoice_number text, country char(2), vat_id text, platform_fee_cents bigint DEFAULT 0,
 period_lock_id uuid REFERENCES acc.period_locks(id),posted_at timestamptz,created_by text,created_at timestamptz NOT NULL DEFAULT now(),
 CHECK((entry_type='reversal')=(reverses_booking_id IS NOT NULL)),
 CHECK((entry_type='replacement')=(supersedes_booking_id IS NOT NULL)),
 CHECK(entry_type NOT IN ('reversal','replacement') OR coalesce(trim(correction_reason),'')<>''),
 CHECK(entry_type<>'draft' OR period_lock_id IS NULL),CHECK(net_cents+vat_cents=gross_cents)
);
CREATE INDEX IF NOT EXISTS acc_tx ON acc.bookings(finance_tx_id);
CREATE TABLE IF NOT EXISTS acc.assets (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(),name text NOT NULL,purchase_booking_id uuid UNIQUE REFERENCES acc.bookings(id),
 acquisition_date date NOT NULL,net_cents bigint NOT NULL,gross_cents bigint NOT NULL,depreciable_cents bigint NOT NULL,
 method text NOT NULL CHECK(method IN ('gwg_instant','digital_1y','linear_afa')),useful_life_months int NOT NULL CHECK(useful_life_months BETWEEN 1 AND 1200),
 disposal_date date,created_at timestamptz DEFAULT now()
);
CREATE TABLE IF NOT EXISTS acc.outgoing_invoices (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(),invoice_number text UNIQUE,status text NOT NULL DEFAULT 'draft' CHECK(status IN ('draft','issued','paid','cancelled')),
 cancels_invoice_id uuid UNIQUE REFERENCES acc.outgoing_invoices(id),entity_id uuid NOT NULL REFERENCES acc.entities(id),
 issue_date date,service_date date NOT NULL,due_date date NOT NULL,leitweg_id text, seller_snapshot jsonb, buyer_snapshot jsonb,tax_regime_snapshot text,lines_json jsonb NOT NULL,
 net_cents bigint,vat_cents bigint,gross_cents bigint,zugferd_doc_id uuid REFERENCES acc.documents(id),xrechnung_doc_id uuid REFERENCES acc.documents(id),
 sent_via_mail_at timestamptz,paid_booking_id uuid REFERENCES acc.bookings(id),created_at timestamptz DEFAULT now()
);
CREATE TABLE IF NOT EXISTS acc.audit_log (
 id bigserial PRIMARY KEY, actor text NOT NULL,action text NOT NULL,target_type text,target_id text,details_json jsonb,created_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS acc.audit_findings (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(),source text NOT NULL CHECK(source IN ('deterministic','ai_chat')),
 severity text NOT NULL CHECK(severity IN ('critical','warning','info')),rule_code text NOT NULL,booking_id uuid REFERENCES acc.bookings(id) ON DELETE SET NULL,
 title text NOT NULL,explanation text,suggested_fix text,status text NOT NULL DEFAULT 'open' CHECK(status IN ('open','resolved','dismissed')),
 created_at timestamptz DEFAULT now(), fingerprint text UNIQUE
);
CREATE OR REPLACE FUNCTION acc.protect() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_TABLE_NAME='bookings' THEN
   IF OLD.entry_type='draft' THEN
     IF TG_OP='DELETE' THEN RETURN OLD; END IF;
     IF NEW.entry_type='draft' THEN RETURN NEW; END IF;
     RAISE EXCEPTION 'GoBD: finalize draft by journal insert';
   END IF;
   IF TG_OP='UPDATE' AND OLD.period_lock_id IS NULL AND NEW.period_lock_id IS NOT NULL
      AND (to_jsonb(OLD)-'period_lock_id')=(to_jsonb(NEW)-'period_lock_id') THEN RETURN NEW; END IF;
   RAISE EXCEPTION 'GoBD violation: posted accounting bookings are immutable; create a reversal entry instead';
 END IF;
 IF TG_TABLE_NAME='outgoing_invoices' THEN
   IF OLD.status='draft' THEN
     IF TG_OP='DELETE' THEN RETURN OLD; END IF;
     RETURN NEW;
   END IF;
   IF TG_OP='UPDATE' AND (OLD.status=NEW.status OR OLD.status='issued' AND NEW.status IN ('paid','cancelled') OR OLD.status='paid' AND NEW.status='cancelled')
     AND (to_jsonb(OLD)-ARRAY['status','sent_via_mail_at','paid_booking_id'])=(to_jsonb(NEW)-ARRAY['status','sent_via_mail_at','paid_booking_id']) THEN RETURN NEW; END IF;
 END IF;
 IF TG_TABLE_NAME='documents' AND TG_OP='UPDATE' THEN
   IF (to_jsonb(OLD)-'parsed_einvoice_json')=(to_jsonb(NEW)-'parsed_einvoice_json') THEN RETURN NEW; END IF;
 END IF;
 RAISE EXCEPTION 'GoBD violation: immutable %',TG_TABLE_NAME;
END $$;
CREATE OR REPLACE FUNCTION acc.number_entry() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.entry_type<>'draft' THEN
   PERFORM pg_advisory_xact_lock(8086);
   IF EXISTS(SELECT FROM acc.period_locks WHERE span @> NEW.payment_date OR span @> NEW.vat_date OR
     (period_type='year' AND period_key=NEW.euer_tax_year::text)) THEN RAISE EXCEPTION 'GoBD: period locked'; END IF;
   SELECT coalesce(max(journal_seq),0)+1 INTO NEW.journal_seq FROM acc.bookings;
   NEW.posted_at=clock_timestamp();
 ELSE NEW.journal_seq=NULL; END IF;
 RETURN NEW;
END $$;
CREATE OR REPLACE TRIGGER number_entry BEFORE INSERT ON acc.bookings FOR EACH ROW EXECUTE FUNCTION acc.number_entry();
CREATE OR REPLACE TRIGGER protect BEFORE UPDATE OR DELETE ON acc.bookings FOR EACH ROW EXECUTE FUNCTION acc.protect();
CREATE OR REPLACE TRIGGER protect BEFORE UPDATE OR DELETE ON acc.documents FOR EACH ROW EXECUTE FUNCTION acc.protect();
CREATE OR REPLACE TRIGGER protect BEFORE UPDATE OR DELETE ON acc.outgoing_invoices FOR EACH ROW EXECUTE FUNCTION acc.protect();
CREATE OR REPLACE TRIGGER protect BEFORE UPDATE OR DELETE ON acc.audit_log FOR EACH ROW EXECUTE FUNCTION acc.protect();
CREATE OR REPLACE TRIGGER protect BEFORE UPDATE OR DELETE ON acc.period_locks FOR EACH ROW EXECUTE FUNCTION acc.protect();
CREATE OR REPLACE TRIGGER protect BEFORE UPDATE OR DELETE ON acc.tax_regimes FOR EACH ROW EXECUTE FUNCTION acc.protect();
