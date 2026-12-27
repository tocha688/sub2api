#!/usr/bin/env python3
"""把 Capy 注册产物（accounts_outlook.jsonl / accounts_outlook.txt）导入 sub2api 账号池。

Capy 账号不是 API Key：credentials 里存 Clerk 会话凭据（client_jwt + session_id）以及
org/device 标识，由后端 capy transport 在每次请求时用 Clerk FAPI 换 60s session JWT
（并回写轮换后的 client_jwt）。api_key 字段只是网关占位（填 email）。

用法:
  python backend/scripts/capy_import_accounts.py \
      --file "C:/Codes/projects/通用注册项目/capy逆向注册/out/accounts_outlook.jsonl" \
      --email admin@sub2api.local --password 'Admin@123456' \
      [--base-url http://127.0.0.1:8080] [--group-id 3] \
      [--proxy 'host:port:user:pass'] [--concurrency 1] [--limit 0] [--dry-run]

文件格式:
  .jsonl  每行 JSON: email,password,clientJwt,sessionId,userId,token,orgId,deviceId,deviceToken,installId
  .txt    每行 9 段: email----password----orgId----deviceId----deviceToken----sessionId----userId----clientJwt----installId
"""
from __future__ import annotations

import argparse
import json
import sys
import time
import urllib.error
import urllib.request
from pathlib import Path

COMPLIANCE_PHRASE = "我已阅读、理解并同意 Sub2API 部署与运营合规承诺"
BATCH_SIZE = 40


def parse_args() -> argparse.Namespace:
    p = argparse.ArgumentParser(description="Import Capy accounts into sub2api")
    p.add_argument("--file", required=True, help="accounts_outlook.jsonl or accounts_outlook.txt")
    p.add_argument("--base-url", default="http://127.0.0.1:8080")
    p.add_argument("--email", required=True, help="sub2api admin email")
    p.add_argument("--password", required=True, help="sub2api admin password")
    p.add_argument("--group-id", type=int, default=0, help="optional group id to bind accounts to")
    p.add_argument("--proxy", default="", help="optional proxy ref applied to every account (id|name|url|host:port:user:pass)")
    p.add_argument("--concurrency", type=int, default=1, help="account concurrency (default 1: Capy runs one jam at a time per account)")
    p.add_argument("--limit", type=int, default=0, help="import at most N accounts (0 = all)")
    p.add_argument("--dry-run", action="store_true")
    return p.parse_args()


def load_accounts(path: Path) -> list[dict]:
    text = path.read_text(encoding="utf-8")
    accounts: list[dict] = []
    if path.suffix.lower() == ".jsonl" or text.lstrip().startswith("{"):
        for line in text.splitlines():
            line = line.strip()
            if not line:
                continue
            raw = json.loads(line)
            accounts.append({
                "email": (raw.get("email") or "").strip(),
                "client_jwt": (raw.get("clientJwt") or raw.get("client_jwt") or "").strip(),
                "session_id": (raw.get("sessionId") or raw.get("session_id") or "").strip(),
                "user_id": (raw.get("userId") or raw.get("user_id") or "").strip(),
                "org_id": (raw.get("orgId") or raw.get("org_id") or "").strip(),
                "device_id": (raw.get("deviceId") or raw.get("device_id") or "").strip(),
                "device_token": (raw.get("deviceToken") or raw.get("device_token") or "").strip(),
                "install_id": (raw.get("installId") or raw.get("install_id") or "").strip(),
            })
    else:
        for line in text.splitlines():
            parts = line.strip().split("----")
            if len(parts) < 8:
                continue
            accounts.append({
                "email": parts[0].strip(),
                "org_id": parts[2].strip(),
                "device_id": parts[3].strip(),
                "device_token": parts[4].strip(),
                "session_id": parts[5].strip(),
                "user_id": parts[6].strip(),
                "client_jwt": parts[7].strip(),
                "install_id": parts[8].strip() if len(parts) > 8 else "",
            })
    return [a for a in accounts if a["email"] and a["client_jwt"] and a["session_id"] and a["org_id"] and a["device_id"]]


def http_json(url: str, method: str, payload: dict | None = None, token: str | None = None, timeout: float = 60.0) -> tuple[int, dict]:
    data = None if payload is None else json.dumps(payload).encode("utf-8")
    req = urllib.request.Request(url, data=data, method=method)
    req.add_header("Accept", "application/json")
    if data is not None:
        req.add_header("Content-Type", "application/json")
    if token:
        req.add_header("Authorization", "Bearer " + token)
    try:
        with urllib.request.urlopen(req, timeout=timeout) as resp:
            body = resp.read().decode("utf-8", "replace")
            try:
                return resp.status, json.loads(body) if body else {}
            except json.JSONDecodeError:
                return resp.status, {"raw": body}
    except urllib.error.HTTPError as e:
        body = e.read().decode("utf-8", "replace")
        try:
            return e.code, json.loads(body) if body else {}
        except json.JSONDecodeError:
            return e.code, {"raw": body}


def login(base_url: str, email: str, password: str) -> str:
    status, body = http_json(base_url + "/api/v1/auth/login", "POST", {"email": email, "password": password})
    data = body.get("data") or {}
    token = data.get("access_token") or data.get("accessToken") or ""
    if status != 200 or not token:
        raise SystemExit(f"login failed: HTTP {status} {body}")
    return token


def accept_compliance(base_url: str, token: str) -> None:
    status, body = http_json(
        base_url + "/api/v1/admin/compliance/accept",
        "POST",
        {"phrase": COMPLIANCE_PHRASE, "language": "zh"},
        token=token,
    )
    if status != 200:
        # 已接受过或无需接受时后端返回业务错误，不阻塞导入。
        print(f"[compliance] accept returned HTTP {status}: {body.get('message') or body}", flush=True)


def build_payload(acc: dict, args: argparse.Namespace) -> dict:
    creds = {
        "api_key": acc["email"],
        "email": acc["email"],
        "client_jwt": acc["client_jwt"],
        "session_id": acc["session_id"],
        "user_id": acc["user_id"],
        "org_id": acc["org_id"],
        "device_id": acc["device_id"],
        "device_token": acc["device_token"],
        "install_id": acc["install_id"],
        "api_protocol": "adaptive",
    }
    item = {
        "name": "capy-" + acc["email"],
        "platform": "capy",
        "type": "apikey",
        "credentials": creds,
        "concurrency": max(1, args.concurrency),
        "priority": 0,
    }
    if args.group_id > 0:
        item["group_ids"] = [args.group_id]
    if args.proxy.strip():
        item["proxy"] = args.proxy.strip()
    return item


def main() -> int:
    args = parse_args()
    base_url = args.base_url.rstrip("/")
    accounts = load_accounts(Path(args.file))
    if args.limit > 0:
        accounts = accounts[: args.limit]
    print(f"[load] {len(accounts)} valid capy accounts from {args.file}", flush=True)
    if not accounts:
        return 1

    payloads = [build_payload(a, args) for a in accounts]
    if args.dry_run:
        print(json.dumps(payloads[0], ensure_ascii=False, indent=2))
        print(f"[dry-run] would create {len(payloads)} accounts")
        return 0

    token = login(base_url, args.email, args.password)
    accept_compliance(base_url, token)

    created = skipped = failed = 0
    t0 = time.time()
    for i in range(0, len(payloads), BATCH_SIZE):
        chunk = payloads[i : i + BATCH_SIZE]
        status, body = http_json(base_url + "/api/v1/admin/accounts/batch", "POST", {"accounts": chunk}, token=token, timeout=180.0)
        if status != 200:
            failed += len(chunk)
            print(f"[batch {i // BATCH_SIZE + 1}] HTTP {status}: {str(body)[:300]}", flush=True)
            continue
        results = ((body.get("data") or {}).get("results")) or []
        ok = sum(1 for r in results if r.get("success"))
        skip = sum(1 for r in results if r.get("skipped"))
        bad = len(results) - ok - skip
        created += ok
        skipped += skip
        failed += bad
        if bad:
            sample = next((r for r in results if not r.get("success") and not r.get("skipped")), None)
            print(f"[batch {i // BATCH_SIZE + 1}] ok={ok} skipped={skip} failed={bad} sample={str(sample)[:200]}", flush=True)
        else:
            print(f"[batch {i // BATCH_SIZE + 1}] ok={ok} skipped={skip}", flush=True)

    print(f"[done] created={created} skipped={skipped} failed={failed} in {time.time() - t0:.1f}s", flush=True)
    return 0 if failed == 0 else 2


if __name__ == "__main__":
    sys.exit(main())
