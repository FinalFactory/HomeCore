import unittest
from unittest.mock import patch, MagicMock

import fints_worker as worker
from fints.exceptions import FinTSClientPINError, FinTSUnsupportedOperation


class WorkerTests(unittest.TestCase):
    def test_camt(self):
        doc = b"""<Document xmlns="urn:iso:std:iso:20022:tech:xsd:camt.053.001.08">
        <BkToCstmrStmt><Stmt><Ntry><Amt Ccy="EUR">1.99</Amt><CdtDbtInd>DBIT</CdtDbtInd>
        <BookgDt><Dt>2026-01-02</Dt></BookgDt><AcctSvcrRef>bank-1</AcctSvcrRef>
        <NtryDtls><TxDtls><RltdPties><Cdtr><Pty><Nm>Shop</Nm></Pty></Cdtr></RltdPties>
        <RmtInf><Ustrd>Invoice</Ustrd></RmtInf></TxDtls></NtryDtls>
        </Ntry></Stmt></BkToCstmrStmt></Document>"""
        entry, = worker.run(dict(action="camt", statement=worker.encode(doc)))["transactions"]
        self.assertEqual(entry["amount_cents"], -199)
        self.assertEqual(entry["counterparty_name"], "Shop")
        self.assertEqual(entry["bank_reference"], "bank-1")

    def test_mt940(self):
        statement = b""":20:START
:25:12345678/123456789
:28C:123/1
:60F:C260101EUR100,00
:61:2601020102D12,34NTRFNONREF//ABC
:86:SHOP
:62F:C260102EUR87,66
-"""
        entry, = worker.run(dict(action="mt940", statement=worker.encode(statement)))["transactions"]
        self.assertEqual(entry["amount_cents"], -1234)
        self.assertEqual(entry["bank_reference"], "ABC")

    @patch("fints_worker.FinTS3PinTanClient")
    def test_classify_pin(self, constructor):
        client = constructor.return_value
        client.fetch_tan_mechanisms.side_effect = FinTSClientPINError("SECRET")
        client.deconstruct.return_value = b"bank-state"
        result = worker.run(dict(action="sync", start="2026-01-02", blz="12345678",
                                 url="https://bank.invalid/", login="user", pin="SECRET",
                                 product_id="test", state_blob=""))
        self.assertTrue(result["auth_error"])
        self.assertNotIn("SECRET", str(result))
        self.assertEqual(result["state_blob"], worker.encode(b"bank-state"))

    def test_pause_resume_and_fallback(self):
        client = MagicMock()
        tan = MagicMock(spec=worker.NeedTANResponse)
        tan.challenge = "Approve"
        tan.decoupled = True
        tan.get_data.return_value = b"challenge"
        client.pause_dialog.return_value = b"dialog"
        client.init_tan_response = tan
        paused = worker.sync(client, dict(action="sync", start="2026-01-01"))
        client.get_sepa_accounts.return_value = [worker.SEPAAccount("DE1", "BIC", "1", "0", "12345678")]
        balance = client.get_balance.return_value
        balance.amount.amount = "10.10"
        balance.amount.currency = "EUR"
        client.get_transactions_xml.side_effect = FinTSUnsupportedOperation()
        client.get_transactions.return_value = []
        with patch.object(worker.NeedRetryResponse, "from_data", return_value=tan):
            result = worker.sync(client, dict(action="resume", start="2026-01-01", **paused))
        client.resume_dialog.assert_called_once_with(b"dialog")
        client.send_tan.assert_called_once_with(tan, "")
        client.get_transactions.assert_called_once()
        self.assertEqual(result["accounts"][0]["balance_cents"], 1010)
