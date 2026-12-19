"""Spike 12's capture proxy addon (mitmdump -s capture.py).

Writes one JSON line per request to $DDS12_FLOWS (default
/capture/flows.jsonl): method, scheme, host, port, path (query values that
look like credentials replaced), the response's status and content type,
whether it was a websocket, the NAMES of every request header, and the
VALUES of only the headers a replay needs and that carry no credential
(anthropic-*, x-app, x-stainless-*, user-agent, accept, content-type,
x-organization-uuid). Never a body, except the "model" field of a Messages
request (the model a replayed one-turn request asks for). Never the value of
Authorization, Cookie, x-api-key or any header whose name says token, key,
secret or session.

The pure half (sanitize) imports nothing from mitmproxy, so harness_test.go
can run it with a plain python3.
"""

import json
import os
import re
from urllib.parse import parse_qsl, urlencode

OUT = os.environ.get("DDS12_FLOWS", "/capture/flows.jsonl")

KEEP = re.compile(
    r"^(anthropic-[a-z0-9-]+|x-app|x-stainless-[a-z0-9-]+|user-agent|accept|content-type|x-organization-uuid)$"
)
DROP = re.compile(r"(authorization|cookie|api-key|apikey|token|secret|session|key|password|signature)", re.I)
SECRET_QUERY = re.compile(r"(token|key|secret|code|signature|sig|password|auth)", re.I)
SECRET_VALUE = re.compile(r"(sk-ant-|bearer\s)", re.I)


def sanitize(method, scheme, host, port, path, headers, body_text=None):
    """One request, as recorded. headers is a list of (name, value)."""
    names = sorted({n.lower() for n, _ in headers})
    kept = {}
    for n, v in headers:
        nl = n.lower()
        if DROP.search(nl) and not KEEP.match(nl):
            continue
        if not KEEP.match(nl):
            continue
        if SECRET_VALUE.search(v):
            continue
        kept[nl] = v
    p, sep, q = path.partition("?")
    if sep:
        pairs = parse_qsl(q, keep_blank_values=True)
        q = urlencode([(k, "<redacted>" if SECRET_QUERY.search(k) or SECRET_VALUE.search(v) else v) for k, v in pairs])
        path = p + "?" + q
    rec = {
        "method": method,
        "scheme": scheme,
        "host": host,
        "port": port,
        "path": path,
        "hdr_names": names,
        "hdrs": kept,
    }
    if method == "POST" and p.startswith("/v1/messages") and body_text:
        try:
            m = json.loads(body_text).get("model")
            if isinstance(m, str) and re.fullmatch(r"[A-Za-z0-9._:-]{1,80}", m):
                rec["model"] = m
        except (ValueError, AttributeError):
            pass
    return rec


def _write(rec):
    with open(OUT, "a", encoding="utf-8") as f:
        f.write(json.dumps(rec, sort_keys=True) + "\n")


def _record(flow, status, ctype, ws):
    r = flow.request
    try:
        body = r.get_text(strict=False) if r.method == "POST" else None
    except ValueError:
        body = None
    rec = sanitize(r.method, r.scheme, r.pretty_host, r.port, r.path, list(r.headers.items(multi=True)), body)
    rec.update({"status": status, "ctype": ctype, "ws": ws, "t": round(r.timestamp_start or 0, 3)})
    _write(rec)


def response(flow):
    resp = flow.response
    _record(flow, resp.status_code if resp else None, resp.headers.get("content-type", "") if resp else "",
            bool(getattr(flow, "websocket", None)))


def error(flow):
    if flow.request is not None and flow.response is None:
        _record(flow, None, "error: " + str(flow.error)[:120] if flow.error else "error", False)
