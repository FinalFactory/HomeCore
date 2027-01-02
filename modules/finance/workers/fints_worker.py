"""One request per process. Only authenticated server storage supplies dialog data."""
import base64
import contextlib
import datetime
import io
import ipaddress
import json
import logging
import socket
import sys
from decimal import Decimal
from urllib.parse import urlsplit
from unittest.mock import patch

import mt940
from defusedxml.ElementTree import fromstring
from fints.client import FinTS3PinTanClient, NeedRetryResponse, NeedTANResponse
from fints.exceptions import (FinTSClientPINError, FinTSClientTemporaryAuthError,
                              FinTSDialogInitError, FinTSUnsupportedOperation)
from fints.models import SEPAAccount

logging.disable(logging.CRITICAL)


def cents(amount):
    value = Decimal(str(amount)) * 100
    if value != int(value):
        raise ValueError()
    return int(value)


def camt(data, pending=False):
    root = fromstring(data, forbid_dtd=True)
    for node in root.iter():
        node.tag = node.tag.split("}")[-1]
    for n in root.iter("Ntry"):
        debit = n.findtext("CdtDbtInd") == "DBIT"
        side = "Cdtr" if debit else "Dbtr"
        party = ".//RltdPties/" + side
        purpose = " ".join(x.text or "" for x in n.findall(".//RmtInf/Ustrd"))
        status = (n.findtext("Sts/Cd") or n.findtext("Sts") or "").strip().upper()
        yield dict(
            amount_cents=cents(n.findtext("Amt")) * (-1 if debit else 1),
            currency=n.find("Amt").get("Ccy"),
            booking_date=(n.findtext("BookgDt/Dt") or n.findtext("BookgDt/DtTm")
                          or n.findtext("ValDt/Dt") or "")[:10],
            value_date=(n.findtext("ValDt/Dt") or n.findtext("ValDt/DtTm") or "")[:10],
            status="pending" if pending or status == "PDNG" else "booked",
            counterparty_name=n.findtext(party + "/Nm") or n.findtext(party + "/Pty/Nm"),
            counterparty_iban=n.findtext(party + "Acct/Id/IBAN"),
            counterparty_bic=n.findtext(".//RltdAgts/" + side + "Agt/FinInstnId/BICFI"),
            purpose=purpose or n.findtext("AddtlNtryInf"),
            bank_reference=n.findtext("AcctSvcrRef") or n.findtext(".//Refs/AcctSvcrRef")
            or n.findtext(".//Refs/EndToEndId"))


def swift(rows):
    for row in rows:
        d = row.data
        yield dict(amount_cents=cents(d["amount"].amount), currency=d["amount"].currency,
                   booking_date=str(d.get("entry_date") or d["date"]),
                   value_date=str(d["date"]), status="booked",
                   counterparty_name=d.get("applicant_name"),
                   counterparty_iban=d.get("applicant_iban"),
                   counterparty_bic=d.get("applicant_bin"),
                   purpose=d.get("purpose") or d.get("transaction_details"),
                   bank_reference=d.get("bank_reference") or d.get("end_to_end_reference"))


def encode(data):
    return base64.b64encode(data).decode("ascii")


def pause(client, challenge, progress):
    if not challenge.decoupled:
        return {"error": True}
    progress.update(dialog=encode(client.pause_dialog()), challenge=encode(challenge.get_data()))
    return dict(paused_dialog_blob=encode(json.dumps(progress).encode()),
                challenge_text=challenge.challenge or "Bitte in der pushTAN-App freigeben",
                is_decoupled=True)


def sync(client, req):
    p = dict(step="init", accounts=[], results=[], start=req["start"])
    resume = req["action"] == "resume"
    if resume:
        p = json.loads(base64.b64decode(req["paused_dialog_blob"]))
        dialog = client.resume_dialog(base64.b64decode(p["dialog"]))
        challenge = NeedRetryResponse.from_data(base64.b64decode(p["challenge"]))
        # python-fints 5.0.1 does not serialize the decoupled flag.
        challenge.decoupled = True
    else:
        if not req.get("state_blob"):
            client.fetch_tan_mechanisms()
        if req.get("tan_mechanism"):
            client.set_tan_mechanism(req["tan_mechanism"])
        dialog = client
    start = datetime.date.fromisoformat(p["start"])
    with dialog:
        while True:
            step = p["step"]
            if step in ("balance", "xml", "mt"):
                acct = SEPAAccount(*p["accounts"][0])
            if step == "init":
                operation = lambda: client.init_tan_response
            elif step == "accounts":
                operation = client.get_sepa_accounts
            elif step == "balance":
                operation = lambda: client.get_balance(acct)
            elif step == "xml":
                operation = lambda: client.get_transactions_xml(acct, start_date=start)
            else:
                operation = lambda: client.get_transactions(acct, start_date=start)
            try:
                if resume:
                    resume = False
                    if step in ("xml", "mt"):
                        # Recreate pagination callbacks without sending a second request.
                        with patch.object(client, "_send_with_possible_retry", return_value=challenge):
                            operation()
                    value = client.send_tan(challenge, "")
                else:
                    value = operation()
            except FinTSUnsupportedOperation:
                if step != "xml":
                    raise
                p["step"] = "mt"
                continue
            if isinstance(value, NeedTANResponse):
                return pause(client, value, p)
            if step == "init":
                p["step"] = "accounts"
            elif step == "accounts":
                p["accounts"] = list(value)
                p["step"] = "balance"
            elif step == "balance":
                p["results"].append(dict(external_id=acct.iban, iban=acct.iban, bic=acct.bic,
                                         currency=value.amount.currency,
                                         balance_cents=cents(value.amount.amount)))
                p["step"] = "xml"
            else:
                if step == "xml":
                    entries = [e for pending, streams in enumerate(value)
                               for s in streams if s for e in camt(s, pending)]
                else:
                    entries = list(swift(value))
                p["results"][-1]["transactions"] = entries
                p["accounts"].pop(0)
                p["step"] = "balance"
            if p["step"] == "balance" and not p["accounts"]:
                return {"accounts": p["results"]}


def run(req):
    if req["action"] in ("camt", "mt940"):
        data = base64.b64decode(req["statement"])
        rows = camt(data) if req["action"] == "camt" else swift(mt940.parse(io.BytesIO(data)))
        return {"transactions": list(rows)}
    if req["action"] not in ("sync", "resume"):
        raise ValueError()
    endpoint = urlsplit(req["url"])
    if endpoint.scheme != "https" or (endpoint.port or 443) != 443 or endpoint.username:
        raise ValueError()
    client = FinTS3PinTanClient(req["blz"], req["login"], req["pin"], req["url"],
                               product_id=req["product_id"],
                               from_data=base64.b64decode(req["state_blob"]) or None)
    client.connection.session.max_redirects = 0
    client.connection.session.trust_env = False
    resolve = socket.getaddrinfo

    def public_only(host, *args, **kwargs):
        results = resolve(host, *args, **kwargs)
        if host != endpoint.hostname or any(not ipaddress.ip_address(x[4][0]).is_global for x in results):
            raise OSError()
        return results

    try:
        with patch.object(socket, "getaddrinfo", public_only):
            result = sync(client, req)
    except Exception as exc:
        # Never forward exception text. Wrapped bank errors can contain credentials.
        result = {"error": True}
        while exc:
            if isinstance(exc, (FinTSClientPINError, FinTSClientTemporaryAuthError, FinTSDialogInitError)) or any(
                    word in str(exc).lower() for word in ("pin", "login", "auth", "9931", "9340", "401", "403")):
                result["auth_error"] = True
                break
            exc = exc.__cause__ or exc.__context__
    try:
        result["state_blob"] = encode(client.deconstruct(including_private=True))
    except Exception:
        result["error"] = True
    return result


if __name__ == "__main__":
    try:
        with contextlib.redirect_stdout(io.StringIO()):
            output = run(json.load(sys.stdin))
        print(json.dumps(output))
    except Exception:
        print('{"error":true}')
