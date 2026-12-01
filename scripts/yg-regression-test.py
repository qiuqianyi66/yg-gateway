#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""
yg-gateway 生产稳定性回归（worst-case 覆盖版）
==============================================
默认打生产实例（127.0.0.1:7863），请确保你知道自己在做什么。

覆盖矩阵（每节独立断言，失败不影响其他节）：
  S1  配置自检          config.json 关键值 vs /status（护栏 500k/300k、rpm 20、append）
  S2  健康基线          N 次非流式小请求 → 期望 100% 200
  S3  护栏 max 边界     ~520k 中文 → 期望 413 context_length_exceeded（本地拦截，不达上游）
  S4  会话 RPM 限流     同 conversationId 连发 N 次 → 期望触发 429（⚠️ 故意打上游冷却，须 --s4 显式开启）
  S5  无效输入族        坏 auth→401；畸形 JSON→400；不存在模型→4xx；空 messages→400
  S6  超大 body         >64MB → 期望 413（body 上限，非 guardrail 拦截）
  S7  流式完整性        M 次 SSE：期望全部 200 且以 data: [DONE] 收尾；另验块结构
                        （object/id 一致/delta 拼接/finish_reason）
  S8  并发无 panic      8 线程 × 2 请求 → 断言全有响应（不挂死）；5xx 比例另立容量判据，\n                        单号承载时显式 SKIP（不适用 ≠ 通过）

用法：python yg-regression-test.py [-n 健康次数] [--model <模型>] [--skip S4,S8] [--base <url>] [--s4]
默认模型 cn:wb-lite（2026-12-01 实测：200 + 正常 content + 积分 Δ0）。
  历史踩点（别再往回改）：cn:hy3 ×0 已被上游下线（400 model_forbidden）；
  cn:hy4flash-free ×0 虽然 200 且 Δ0，但 finish_reason=length + content=""（推理吃满预算，空回答），
  拿它跑健康基线会把「空回答」当成通过。失败可改 --model cn:deepseek-v4.1-flash ×0.11（付费）
--base 切换测试端口（如 http://127.0.0.1:7864），避免打生产
"""
import argparse
import json
import os
import statistics
import sys
import threading
import time
import urllib.error
import urllib.request

BASE = "http://127.0.0.1:7863"
CONFIG_PATH = r"D:\yg-gateway\config.json"
DEFAULT_MODEL = "cn:wb-lite"
FALLBACK_MODEL = "cn:deepseek-v4.1-flash ×0.11"
FAKE_MODEL = "nonexistent-model-xyz"

PASS, FAIL = [], []


def load_key():
    if not os.path.exists(CONFIG_PATH):
        print(f"[fatal] 找不到配置文件 {CONFIG_PATH}")
        print("        生产实例没装？先看 D:\\yg-gateway\\ 目录，或用 --base 指向测试端口。")
        sys.exit(2)
    with open(CONFIG_PATH, encoding="utf-8") as f:
        cfg = json.load(f)
    key = cfg.get("api_key")
    if not key:
        print(f"[fatal] {CONFIG_PATH} 里没有 api_key 字段")
        sys.exit(2)
    return key


def probe_model(base, key, model):
    """探一发：返回 (status, data, dt, content)。content 为空也算不可用（空回答不是健康基线）。"""
    st, data, dt, _ = request("/v1/chat/completions", key,
                              {"model": model, "messages": [{"role": "user", "content": "probe"}]})
    content = ""
    if st == 200 and isinstance(data, dict):
        try:
            content = data["choices"][0]["message"].get("content") or ""
        except Exception:
            content = ""
    return st, data, dt, content


def list_free_candidates(base, key):
    """只列名不探测：×0 或没有倍率标注的模型（倍率未知 ≠ 免费，所以命名字面义只是候选）。"""
    import re as _re
    st, data, _, _ = request("/v1/models", key, body=None)
    if st != 200 or not isinstance(data, dict):
        return []
    ids = [m.get("id") for m in (data.get("data") or []) if isinstance(m, dict) and m.get("id")]
    return [i for i in ids if ("×" not in i or _re.search(r"×0(\.0+)?$", i))]


def pick_free_model(base, key, exclude=None, max_try=4):
    """失败时先找免费替代，不要直接回退付费。

    为什么（2026-12-01 实测）：默认模型 cn:hy3 ×0 被上游下线，旧逻辑当场回退到
    cn:deepseek-v4.1-flash ×0.11，一轮回归白烧约 12 credits。先试免费车道，全不通再谈付费。
    """
    for cand in list_free_candidates(base, key)[:max_try]:
        if cand == exclude:
            continue
        st, _d, _dt, content = probe_model(base, key, cand)
        if st == 200 and (content or "").strip():
            return cand
    return None


def preflight(base, key):
    """开跑前探活：网关不通就立刻死，不卡 180s 超时。"""
    import socket
    host, port = base.replace("http://", "").replace("https://", "").split(":")
    if "/" in port:
        port = port.split("/")[0]
    port = int(port)
    try:
        s = socket.create_connection((host, port), timeout=1.5)
        s.close()
    except Exception as e:
        print(f"[fatal] 网关 {base} 连不上（{e}）")
        print("        先确认服务在跑：netstat -ano | findstr :7863")
        print("        本机守护：powershell -File scripts/yg-gateway-watch.ps1（幂等，不健康会拉起）")
        sys.exit(2)
    # 打一下 /status 看池子健康数，给用户个底
    try:
        st, data, _, _ = request("/status", key, body=None)
        if st == 200:
            healthy = data.get("healthy", "?")
            total = data.get("total", "?")
            cooling = data.get("cooling", 0)
            disabled = data.get("disabled", 0)
            accts = data.get("accounts") or []
            paused = sum(1 for a in accts if isinstance(a, dict) and a.get("paused"))
            print(f"[preflight] /status OK  healthy={healthy}/{total}  cooling={cooling}"
                  f"  disabled={disabled}  paused={paused}")
            if healthy == 0 or healthy == "?":
                print("        ⚠️ 零健康账号，S2/S7 等真实请求用例大概率会 503")
            elif isinstance(healthy, int) and isinstance(total, int) and total > 1 and healthy < total:
                # 2026-12-01：4 个号里 3 个 paused，只有 1 个承载 → S8 并发 16 请求打出 9 个 503。
                # 这条不判 FAIL（503 是池子容量问题，不是网关 bug），但必须让人一眼看见。
                print(f"        ⚠️ 仅 {healthy}/{total} 个账号在承载（paused={paused} disabled={disabled}），"
                      f"并发用例会撞单号在飞上限（实测 S8 会出多个 503）")
    except Exception:
        pass  # /status 不通不挡，后面 S1 会报


def request(path, key, body=None, headers=None, stream=False, timeout=180):
    url = BASE + path
    data = body if body is None else json.dumps(body).encode("utf-8")
    req = urllib.request.Request(url, data=data, method="POST" if body is not None else "GET")
    req.add_header("Authorization", "Bearer " + key)
    req.add_header("Content-Type", "application/json")
    for k, v in (headers or {}).items():
        req.add_header(k, v)
    t0 = time.time()
    try:
        with urllib.request.urlopen(req, timeout=timeout) as resp:
            raw = resp.read()
            extra = {"x_gateway_warning": resp.headers.get("X-Gateway-Warning"),
                     "retry_after": resp.headers.get("Retry-After")}
            if stream:
                return resp.status, raw.decode("utf-8", "replace"), time.time() - t0, extra
            try:
                return resp.status, json.loads(raw.decode("utf-8")), time.time() - t0, extra
            except Exception:
                return resp.status, {"_raw": raw[:200].decode("utf-8", "replace")}, time.time() - t0, extra
    except urllib.error.HTTPError as e:
        raw = e.read()
        try:
            data = json.loads(raw.decode("utf-8"))
        except Exception:
            data = {"_raw": raw[:200].decode("utf-8", "replace")}
        extra = {"x_gateway_warning": e.headers.get("X-Gateway-Warning"),
                 "retry_after": e.headers.get("Retry-After")}
        return e.code, data, time.time() - t0, extra
    except Exception as e:
        return -1, {"error": str(e)}, time.time() - t0, {}


def check(name, cond, detail=""):
    if cond:
        PASS.append(name)
        print(f"  [PASS] {name} {detail}")
    else:
        FAIL.append(name)
        print(f"  [FAIL] {name} {detail}")


SKIPPED = []


def skip_check(name, why):
    """「不适用」既不是 PASS 也不是 FAIL：记一行 SKIP 并写明原因。

    2026-12-01 修：S8 原来打 `[obs] 5xx=9` 却判 PASS —— 标题写着「无 5xx」，实际判据只查
    「有响应」。单号承载时 503 是容量问题不是缺陷，但那不等于「通过」：把不适用记成 PASS
    等于给后续看报告的人一个假绿灯。
    """
    SKIPPED.append(name)
    print(f"  [SKIP] {name}：{why}")


def s1_config(key):
    print("\n== S1 配置自检 ==")
    with open(CONFIG_PATH, encoding="utf-8") as f:
        c = json.load(f)
    # 断言不变式而非某个快照值：早先这里写死 ==500000/==300000，配置调到 1M 后
    # 每天假红一条。真正要守的是「上限可用 + 警告值确实低于上限」——warn >= max
    # 会让警告永远不触发，那才是缺陷。
    mx = c["guardrails"].get("context_max_tokens")
    warn = c["guardrails"].get("context_warn_tokens")
    check("config guardrails 合法（warn < max 且均 > 0）",
          isinstance(mx, int) and isinstance(warn, int) and 0 < warn < mx,
          f"max={mx} warn={warn}")
    check("config prompt append",
          c["prompt"].get("mode") == "append", f"mode={c['prompt'].get('mode')}")
    check("config session_rpm=20",
          c["guardrails"].get("session_rpm") == 20)
    try:
        s = request("/status", key, body=None)[1]
        gs = s.get("guardrail_stats", {})
        print(f"  /status guardrail_stats={json.dumps(gs, ensure_ascii=False)}")
        check("status endpoint 可达", True)
    except Exception as e:
        check("status endpoint 可达", False, str(e))


def s2_healthy(key, model, n):
    print(f"\n== S2 健康基线 {n} 次（model={model}）==")
    ok, errs, pts, dts = 0, [], [], []
    for i in range(1, n + 1):
        st, data, dt, _ = request("/v1/chat/completions", key,
                                  {"model": model, "messages": [{"role": "user", "content": f"ping #{i} 稳定性回归"}], "stream": False})
        if st == 200:
            ok += 1
            pts.append(data.get("usage", {}).get("prompt_tokens", 0))
            dts.append(dt)
        else:
            errs.append((st, (data.get("error") or {}).get("code") if isinstance(data.get("error"), dict) else None))
        if i % 50 == 0:
            print(f"  progress {i}/{n}")
    check("100% 200", ok == n, f"{ok}/{n}")
    if errs:
        from collections import Counter
        print(f"  non200={Counter(errs)}")
    if pts:
        print(f"  prompt_tokens min={min(pts)} avg={statistics.mean(pts):.1f} max={max(pts)} stdev={statistics.pstdev(pts):.2f}")
        check("prompt_tokens 稳定(stdev<2)", statistics.pstdev(pts) < 2, f"stdev={statistics.pstdev(pts):.2f}")
    if dts:
        print(f"  耗时 avg={statistics.mean(dts):.2f}s p95={sorted(dts)[int(len(dts)*0.95)-1]:.2f}s")


def s3_max_boundary(key, model):
    # 边界要跟着实际配置走：早先写死「520k 字符」压在 500k 上限之上，
    # 配置调到 1M 之后这条永远不触发，每天报一条假红。
    with open(CONFIG_PATH, encoding="utf-8") as f:
        mx = json.load(f)["guardrails"].get("context_max_tokens") or 500000
    # 字符→token 按 1:1 粗估（中文实际略高于此，够越界即可）
    n_chars = int(mx * 1.05) + 20000
    if n_chars > 2_000_000:
        # 超长文本本身要几 MB、构造与传输都慢，且本地护栏是逐字计数的
        # 确定性路径，不值得为一个配置值付这个代价。
        print(f"  [skip] 配置 max={mx} → 需构造 {n_chars} 字符，超过 2M 安全阈值，本轮不判定")
        return
    print(f"\n== S3 护栏 max 边界（配置 max={mx}，构造 ~{n_chars} 字符）==")
    big = "测" * n_chars
    st, data, dt, extra = request("/v1/chat/completions", key,
                                  {"model": model, "messages": [{"role": "user", "content": big}], "stream": False})
    code = (data.get("error") or {}).get("code") if isinstance(data.get("error"), dict) else None
    check("413 + context_length_exceeded", st == 413 and code == "context_length_exceeded",
          f"status={st} code={code} dt={dt:.1f}s")
    print(f"  msg={str((data.get('error') or {}).get('message'))[:90]}")


def s4_session_rpm(key, model, n=21, workers=6):
    from collections import Counter
    print(f"\n== S4 会话 RPM 限流（同 conversationId 共 {n} 次 / {workers} 并发，rpm=20）==")
    cid = f"reg-rpm-{int(time.time())}"
    results, lock = [], threading.Lock()
    todo = list(range(1, n + 1))

    def worker():
        while True:
            with lock:
                if not todo:
                    return
                i = todo.pop(0)
            st, data, _, _ = request("/v1/chat/completions", key,
                                     {"model": model, "conversationId": cid,
                                      "messages": [{"role": "user", "content": f"rpm #{i}"}], "stream": False})
            code = ""
            if isinstance(data, dict) and isinstance(data.get("error"), dict):
                code = data["error"].get("code") or ""
            with lock:
                results.append((i, st, code))

    # 用 workers 个线程抽取 n 个任务：并发不超过 global_max_in_flight（=6），
    # 否则大部分请求会先被全局准入 429（server_busy）挡掉、根本进不到会话护栏，
    # 会话窗口永远凑不满 20 次 —— 2026-11-19 实测：直接开 21 线程时 15/21 是
    # server_busy，脚本却只数「有没有 429」于是假通过。
    threads = [threading.Thread(target=worker) for _ in range(workers)]
    t0 = time.time()
    for t in threads:
        t.start()
    for t in threads:
        t.join(300)
    alive = sum(1 for t in threads if t.is_alive())
    results.sort()
    seq = [st for _, st, _ in results]
    codes = Counter(c for _, st, c in results if st == 429)
    n_busy = codes.get("server_busy", 0)
    n_session = codes.get("session_rate_limit", 0)
    n_unserved = sum(1 for s in seq if s in (503, -1))
    served = len(seq) - n_busy - n_unserved
    print(f"  状态分布={Counter(seq)}  429 细分={dict(codes)}  进入业务层={served}/{n}  耗时={time.time()-t0:.1f}s")
    if served >= n:
        # 关键：必须是 session_rate_limit，不能被 server_busy / key 级 429 冒充。
        check("会话 RPM 触发（21 次全部进入业务层 → 第 21 次必被 session_rate_limit 拒）",
              n_session >= 1, f"n_session={n_session} codes={dict(codes)}")
    else:
        print(f"  [skip] 仅 {served}/{n} 进入业务层（server_busy={n_busy} 未受理={n_unserved}），"
              "会话窗口凑不满，本轮不判定")
    check("无线程挂死", alive == 0, f"alive={alive}")
    # 客户端侧异常（连接重置/超时）取决于拒绝时机与连接复用，属外部状态：报观察不判 FAIL。
    if n_unserved:
        print(f"  [obs] 客户端未拿到响应的请求 {n_unserved} 条（连接重置/超时），不计入判定")


def s5_invalid_inputs(key, model):
    print("\n== S5 无效输入族（错误处理最坏情景）==")
    # 5.1 坏 auth（POST 带 body）
    # 必须显式 Connection: close。服务端拒绝时未读请求体就直接返回 401，Go 因此
    # 发送 Connection: close；若客户端复用这条已关闭的连接，第二次写入会吃到
    # RST(10054)，urllib 不重试 → 断言变成 status=-1 的假红。
    # 这不是服务端缺陷（拒绝即断开是防御性行为），是脚本的连接脆弱性。
    st, data, _, _ = request("/v1/chat/completions", "sk-bad-key",
                             {"model": model, "messages": [{"role": "user", "content": "hi"}]},
                             headers={"Connection": "close"})
    check("坏 auth → 401", st == 401, f"status={st}")
    # 5.2 畸形 JSON
    url = BASE + "/v1/chat/completions"
    req = urllib.request.Request(url, data=b"{not-json", method="POST")
    req.add_header("Authorization", "Bearer " + key)
    req.add_header("Content-Type", "application/json")
    try:
        with urllib.request.urlopen(req, timeout=30) as resp:
            st, raw = resp.status, resp.read()
    except urllib.error.HTTPError as e:
        st, raw = e.code, e.read()
    check("畸形 JSON → 4xx", 400 <= st < 500, f"status={st}")
    # 5.3 不存在模型（账号冷却期会先 503 no_healthy_account，属上游状态非模型校验）
    st, data, _, _ = request("/v1/chat/completions", key,
                             {"model": FAKE_MODEL, "messages": [{"role": "user", "content": "hi"}]})
    code = ((data.get("error") or {}).get("code")) if isinstance(data.get("error"), dict) else None
    check("不存在模型 → 4xx 或冷却 503", 400 <= st < 500 or st == 503,
          f"status={st} code={code}")
    # 清理假模型冷却：测试发的假模型名会触发 11102 负缓存，从 state.json 里删掉避免污染面板
    _cleanup_fake_model_cooldown()
    # 5.4 空 messages（append 模式会补 persona 为第一条 system → 预期 200 透传）
    st, data, _, _ = request("/v1/chat/completions", key, {"model": model, "messages": []})
    check("空 messages append 补全后透传", st == 200, f"status={st}")
    # 5.5 无 body
    req = urllib.request.Request(url=BASE + "/v1/chat/completions", data=b"", method="POST")
    req.add_header("Authorization", "Bearer " + key)
    try:
        with urllib.request.urlopen(req, timeout=30) as resp:
            st = resp.status
    except urllib.error.HTTPError as e:
        st = e.code
    check("空 body → 4xx", 400 <= st < 500, f"status={st}")


def _cleanup_fake_model_cooldown():
    """从 state.json 里删掉假模型 FAKE_MODEL 的冷却条目，避免测试污染面板。"""
    state_path = r"D:\yg-gateway\data\state.json"
    if not os.path.exists(state_path):
        return
    try:
        with open(state_path, encoding="utf-8") as f:
            state = json.load(f)
        cleaned = 0
        for uid, acct in state.get("accounts", {}).items():
            mcs = acct.get("model_cooldowns") or {}
            if FAKE_MODEL in mcs:
                del mcs[FAKE_MODEL]
                cleaned += 1
        if cleaned:
            with open(state_path, "w", encoding="utf-8") as f:
                json.dump(state, f, ensure_ascii=False, indent=2)
            print(f"  [cleanup] 已从 state.json 删除 {cleaned} 个账号的 {FAKE_MODEL} 冷却条目")
    except Exception as e:
        print(f"  [warn] 清理假模型冷却失败: {e}")


def s6_huge_body(key, model):
    print("\n== S6 超大 body（>64MB 上限）==")
    big = "a" * (64 * 1024 * 1024 + 100)
    payload = json.dumps({"model": model, "messages": [{"role": "user", "content": big}]}).encode("utf-8")
    req = urllib.request.Request(BASE + "/v1/chat/completions", data=payload, method="POST")
    req.add_header("Authorization", "Bearer " + key)
    req.add_header("Content-Type", "application/json")
    t0 = time.time()
    st, raw, code = None, b"", None
    try:
        with urllib.request.urlopen(req, timeout=120) as resp:
            st, raw = resp.status, resp.read()
    except urllib.error.HTTPError as e:
        st, raw = e.code, e.read()
    except (ConnectionResetError, ConnectionAbortedError, urllib.error.URLError) as e:
        # 服务器读超限 body 时主动断连（Go MaxBytesReader 标准行为）= 拒绝生效
        st = -2
    if st == -2:
        check("超大 body 被拒（413 或服务器断连）", True, "connection reset（服务器主动拒绝）")
        return
    try:
        code = (json.loads(raw.decode("utf-8")).get("error") or {}).get("code")
    except Exception:
        code = None
    check("超大 body → 413", st == 413, f"status={st} code={code} dt={time.time()-t0:.1f}s")


def s7_stream(key, model, n=5):
    print(f"\n== S7 流式 SSE 完整性 {n} 次 ==")
    ok, bad = 0, []
    first_text = None
    for i in range(n):
        st, text, _, extra = request("/v1/chat/completions", key,
                                     {"model": model, "messages": [{"role": "user", "content": f"stream #{i} 请流式回复"}], "stream": True},
                                     stream=True)
        if st == 200:
            lines = [l for l in text.split("\n") if l.startswith("data: ")]
            done = text.rstrip().endswith("data: [DONE]")
            if done and lines:
                ok += 1
                if first_text is None:
                    first_text = text
            else:
                bad.append((i, "missing-DONE"))
        else:
            bad.append((i, f"status={st}"))
    check(f"{n}/{n} SSE 完整", ok == n, f"{ok}/{n}")
    if bad:
        print(f"  bad={bad}")

    # 结构契约（只查第一条流：够用、省输出）。S7 原来只验「有 [DONE]」——object 改名、
    # delta 缺失、id 每块不一致都能照样通过，而客户端解析会炸。
    if first_text:
        chunks, parse_err = [], 0
        for l in first_text.split("\n"):
            if not l.startswith("data: "):
                continue
            payload = l[6:].strip()
            if payload == "[DONE]":
                continue
            try:
                chunks.append(json.loads(payload))
            except Exception:
                parse_err += 1
        check("S7 每块都是合法 JSON", parse_err == 0 and bool(chunks), f"chunks={len(chunks)} 坏块={parse_err}")
        objs = {c.get("object") for c in chunks if isinstance(c, dict)}
        check("S7 object=chat.completion.chunk", objs == {"chat.completion.chunk"}, str(sorted(x for x in objs if x)))
        ids = {c.get("id") for c in chunks if isinstance(c, dict)}
        check("S7 同一条流 id 一致且非空", len(ids) == 1 and all(ids), f"不同 id 数={len(ids)}")
        joined = ""
        for c in chunks:
            ch = c.get("choices") or [{}]
            joined += ((ch[0] or {}).get("delta") or {}).get("content") or ""
        check("S7 delta 拼接后非空", bool(joined.strip()), f"len={len(joined)}")
        fins = []
        for c in chunks:
            ch = c.get("choices") or [{}]
            fins.append((ch[0] or {}).get("finish_reason"))
        known = [f for f in fins if f in ("stop", "length", "content_filter", "tool_calls", "function_call")]
        check("S7 至少一块带 finish_reason", bool(known), str(known))


def s8_concurrency(key, model):
    print("\n== S8 并发 8 线程 × 2 请求（断言不挂死；5xx 另判容量）==")
    results = []
    lock = threading.Lock()

    def worker(w):
        for j in range(2):
            st, data, dt, _ = request("/v1/chat/completions", key,
                                      {"model": model, "messages": [{"role": "user", "content": f"conc w{w} #{j}"}], "stream": False})
            # 传输层错误（st == -1）要带原因：只打一个 -1 等于没给现场（同 rehearsal 那条教训）
            err = ""
            if st == -1 and isinstance(data, dict):
                err = str(data.get("error") or "")
            with lock:
                results.append((st, dt, err))

    threads = [threading.Thread(target=worker, args=(w,)) for w in range(8)]
    t0 = time.time()
    for t in threads:
        t.start()
    for t in threads:
        t.join(timeout=180)
    alive = sum(1 for t in threads if t.is_alive())
    st_counts = {}
    for s, _, _e in results:
        st_counts[s] = st_counts.get(s, 0) + 1
    total = len(results)
    # 2026-12-01 修：原来把传输层失败（st == -1）也算成"有响应"，于是
    # `状态分布={503:9, -1:1, 200:6}` 仍然 PASS —— 而"请求没回来"本身就是挂死，
    # 正是本节要拦的东西。现在只把**拿到 HTTP 状态**的算响应。
    nerr = sum(1 for s, _d, _e in results if s == -1)
    ok_resp = total - nerr
    print(f"  {ok_resp}/{total} 返回 HTTP 状态  分布={st_counts}  耗时={time.time()-t0:.1f}s")
    check("全部请求返回 HTTP 状态（并发不挂死）", nerr == 0 and total == 16, f"{ok_resp}/{total}，传输层失败={nerr}")
    if nerr:
        msgs = sorted({e for _s, _d, e in results if e})
        for m in msgs[:3]:
            print(f"  [err] 传输层失败原因：{m[:200]}")
    n5xx = sum(1 for s, _d, _e in results if s >= 500)
    print(f"  [obs] 5xx={n5xx} transport_err={nerr} alive={alive}")

    # 判据二（容量）：5xx 比例。它只在池子里有 ≥2 个健康号时成立 ——
    # 单号承载时 503 撞的是**在飞上限**，属容量事实而不是网关缺陷，因此显式 SKIP 并写明，
    # 不判 PASS（不适用 ≠ 通过），也不判 FAIL（否则天天红、训练人忽略红灯）。
    st, sdata, _, _ = request("/status", key, body=None)
    healthy = sdata.get("healthy") if (st == 200 and isinstance(sdata, dict)) else None
    tot = sdata.get("total") if (st == 200 and isinstance(sdata, dict)) else None
    if isinstance(healthy, int) and isinstance(tot, int) and healthy >= 2:
        ratio = n5xx / max(total, 1)
        check(f"并发 5xx 比例 <50%（容量，healthy={healthy}/{tot}）", ratio < 0.5, f"{n5xx}/{total}")
    else:
        skip_check("并发 5xx 比例",
                   f"池子 healthy={healthy}/{tot}（单号承载，503 是在飞上限不是缺陷）；要看容量判据请先恢复账号")


def s9_contract(key, model):
    """S9 响应契约：只断言**实测过**的 OpenAI 兼容不变量。

    为什么需要：internal/server 是入站侧最常改的包，而 S2/S7 只看状态码与 [DONE]，
    字段被改坏时状态码照样 200、[DONE] 照样有 —— 客户端却在解析时炸。
    这里刻意**不**断言 `id` 前缀/`model` 回显格式：实测 id 是 32 位十六进制、model 回显
    去掉了 `cn:` 前缀与成本后缀，这些是现状而非契约，写死只会制造假红。
    """
    print("\n== S9 响应契约（OpenAI 兼容字段）==")
    st, data, dt, _ = request("/v1/chat/completions", key,
                             {"model": model, "messages": [{"role": "user", "content": "ping"}],
                              "max_tokens": 16, "stream": False})
    if st != 200 or not isinstance(data, dict):
        check("S9 取到 200 响应", False, f"status={st}")
        return
    check("S9 取到 200 响应", True, f"dt={dt:.1f}s")

    need = {"choices", "created", "id", "model", "object", "usage"}
    missing = need - set(data.keys())
    check("S9 顶层字段齐备", not missing, f"缺={sorted(missing)}" if missing else "choices/created/id/model/object/usage")

    check("S9 object=chat.completion", data.get("object") == "chat.completion", str(data.get("object")))
    check("S9 id 非空字符串", isinstance(data.get("id"), str) and len(data.get("id") or "") >= 8,
          str(data.get("id"))[:12])
    check("S9 created 是整数", isinstance(data.get("created"), int), str(type(data.get("created")).__name__))

    ch = data.get("choices")
    ok_ch = isinstance(ch, list) and len(ch) > 0
    check("S9 choices 非空数组", ok_ch, f"len={len(ch) if isinstance(ch, list) else 'n/a'}")
    if ok_ch:
        c0 = ch[0] or {}
        msg = c0.get("message") or {}
        check("S9 message.role=assistant", msg.get("role") == "assistant", str(msg.get("role")))
        check("S9 message.content 是字符串", isinstance(msg.get("content"), str),
              type(msg.get("content")).__name__)
        check("S9 finish_reason 已知", c0.get("finish_reason") in
              ("stop", "length", "content_filter", "tool_calls", "function_call"), str(c0.get("finish_reason")))

    u = data.get("usage") or {}
    trio = ("prompt_tokens", "completion_tokens", "total_tokens")
    got = [k for k in trio if isinstance(u.get(k), int)]
    check("S9 usage 三件套齐全且为整数", len(got) == 3, f"有={got} 全量键={sorted(u.keys())[:6]}…")
    if len(got) == 3:
        print(f"  [obs] usage: prompt={u['prompt_tokens']} completion={u['completion_tokens']} "
              f"total={u['total_tokens']}（附 credit={u.get('credit')}）")

    # 观测（不是断言）：Anthropic 客户端只带 x-api-key 会 401，这是 P0-1 待修项；
    # 修复后这里应变成 200 —— 届时把本行改成断言即可（不预先写死成"期望 401"）。
    # 注意：不能走 request() —— 它无条件加 `Authorization: Bearer`，那样"只带 x-api-key"就是假观测
    # （实测第一次就是这个错误：打印出 200，与手工探针的 401 相矛盾）。这里自己拼请求，只放一个头。
    import urllib.request as _u
    import urllib.error as _ue
    _body = json.dumps({"model": model, "messages": [{"role": "user", "content": "ping"}],
                        "max_tokens": 8}).encode("utf-8")
    _req = _u.Request(BASE + "/v1/chat/completions", data=_body, method="POST")
    _req.add_header("Content-Type", "application/json")
    _req.add_header("x-api-key", key)          # 只有这一个鉴权头
    try:
        with _u.urlopen(_req, timeout=30) as _r:
            st2, d2 = _r.status, json.loads(_r.read().decode("utf-8"))
    except _ue.HTTPError as _e:
        _raw = _e.read().decode("utf-8", "replace")
        try: d2 = json.loads(_raw)
        except Exception: d2 = {"_raw": _raw[:120]}
        st2 = _e.code
    except Exception as _e:
        st2, d2 = -1, {"error": str(_e)}
    code2 = (d2.get("error") or {}).get("code") if isinstance(d2, dict) else None
    print(f"  [obs] 仅 x-api-key 鉴权（不带 Authorization）: HTTP {st2} code={code2}"
          f" —— P0-1 待修项；修好后应为 200，届时升级为断言")


def main():
    global BASE
    ap = argparse.ArgumentParser()
    ap.add_argument("-n", type=int, default=20, help="S2 健康基线次数（上游慢时建议 20）")
    ap.add_argument("--model", default=DEFAULT_MODEL)
    ap.add_argument("--skip", default="", help="逗号分隔：S3,S4 等")
    ap.add_argument("--s4", action="store_true",
                    help="显式开启 S4（21 连发触发上游冷却，只该在有账号余量时跑）")
    ap.add_argument("--auto-free-model", action="store_true",
                    help="忽略默认模型，自动从 /v1/models 里挑一个实测可用的零积分车道")
    ap.add_argument("--base", default=BASE, help="网关地址（默认生产 7863；测试用 7864）")
    args = ap.parse_args()
    skip = {s.strip().upper() for s in args.skip.split(",") if s.strip()}

    BASE = args.base

    key = load_key()
    model = args.model
    user_pinned_model = (args.model != DEFAULT_MODEL)  # 用户手动指定了模型就不自动 fallback
    print(f"yg-gateway 稳定性回归  base={BASE} model={model} skip={skip or '-'}")
    print(f"时间: {time.strftime('%Y-%m-%d %H:%M:%S')}")

    preflight(BASE, key)

    # --auto-free-model：不看默认模型，直接挑一条实测可用的零积分车道
    if args.auto_free_model:
        picked0 = pick_free_model(BASE, key)
        if not picked0:
            print("[fatal] --auto-free-model：/v1/models 里 ×0/无倍率候选没有一条通过（200 + 非空 content）")
            sys.exit(2)
        model = picked0
        print(f"  [probe] 自动选定免费车道 {model}")

    # 模型探测（含 fallback）。判据① HTTP 200 ② content 非空：
    # 空回答不能当健康基线（2026-12-01 踩过：16-token 预算下 13 个模型都"空"，那是预算不足不是缺陷）。
    st, data, dt, content = probe_model(BASE, key, model)
    if st == 200 and not (content or "").strip():
        print(f"  [probe] {model} 返回 200 但 content 为空 → 不算可用"
              f"（若上游 max_tokens 很小，这是预算被 thinking 吃满，不是网关缺陷）")
        st = 0
        data = {"error": {"code": "empty_content"}}
    if st != 200:
        err_code = (data.get("error") or {}).get("code") if isinstance(data.get("error"), dict) else None
        print(f"  [probe] {model} 失败 status={st} code={err_code}")
        if err_code in ("no_healthy_account", "no_healthy_upstream"):
            print("        池子全冷却/全禁用，先跑 /status 看账号状态，别急着跑回归")
        if user_pinned_model:
            free = list_free_candidates(BASE, key)
            print(f"        你手动指定了 --model，不自动 fallback；当前免费候选：{', '.join(free) or '（无）'}")
            sys.exit(2)
        # 先试免费替代，全不通再谈付费（旧逻辑直接回退付费，一轮白烧约 12 credits）
        picked = pick_free_model(BASE, key, exclude=model)
        if picked:
            print(f"        自动切到免费车道 {picked}（零积分）")
            model = picked
            st, data, dt, content = probe_model(BASE, key, model)
        if st != 200:
            print(f"        回退到 {FALLBACK_MODEL}（⚠️ 付费模型，会耗积分）")
            model = FALLBACK_MODEL
            st, data, dt, content = probe_model(BASE, key, model)
            if st != 200:
                err2 = (data.get("error") or {}).get("code") if isinstance(data.get("error"), dict) else None
                print(f"  [probe] {FALLBACK_MODEL} 也失败 status={st} code={err2}")
                print("        免费车道与付费回退都打不通：先看 /status 池子状态，或上游 CodeBuddy 挂了")
                sys.exit(2)
    if not (content or "").strip():
        print(f"  [probe] {model} 仍无内容，但状态 200：S2/S7 会把这当通过，请人工确认 max_tokens 设置")
    print(f"  [probe] {model} OK dt={dt:.1f}s")

    # S4 默认 skip：它会故意打 21 连发触发 429，污染生产账号冷却，属「显式点名才跑」。
    # 2026-11-19 修：原写法 `if "S4" not in skip: skip.add("S4")` 把 S4 无条件加进
    # skip，导致这节**永远不执行**——注释里「加 --skip 其他节来开启」在代码里不成立，
    # RPM 限流这条防线因此从未被回归覆盖。现在改为 --s4 显式开启。
    s4_enabled = args.s4 and "S4" not in skip
    skip_with_s4_default = set(skip)
    if not s4_enabled:
        skip_with_s4_default.add("S4")

    # S4 会话限流放最后：21 连发会打上游账号冷却，避免污染其他节
    if "S1" not in skip_with_s4_default: s1_config(key)
    if "S2" not in skip_with_s4_default: s2_healthy(key, model, args.n)
    if "S3" not in skip_with_s4_default: s3_max_boundary(key, model)
    if "S5" not in skip_with_s4_default: s5_invalid_inputs(key, model)
    if "S6" not in skip_with_s4_default: s6_huge_body(key, model)
    if "S7" not in skip_with_s4_default: s7_stream(key, model)
    if "S9" not in skip_with_s4_default: s9_contract(key, model)
    if "S8" not in skip_with_s4_default: s8_concurrency(key, model)
    if "S4" not in skip_with_s4_default: s4_session_rpm(key, model)

    print("\n" + "=" * 50)
    print(f"PASS {len(PASS)} | FAIL {len(FAIL)} | SKIP {len(SKIPPED)}")
    if SKIPPED:
        print("SKIP 项（不适用，不算通过）:", SKIPPED)
    if FAIL:
        print("FAIL 项:", FAIL)
        sys.exit(1)
    print("全部通过")


if __name__ == "__main__":
    main()
