#!/usr/bin/env python3
"""Замер выбора инструмента решающей моделью на замороженном holdout.

Кандидаты — плотные top-k (косинус по векторам каталога), выбор — модель,
обученная отвечать на типизированные вопросы (OpenRouter Decisions API).

    export OPENROUTER_API_KEY=...           # или ~/.local/share/opencode/auth.json
    python3 tools/holdout/decide.py --vectors /tmp/emb-holdout.json \
        --out /tmp/dec-rep3.json --repeats 3

Две конвенции ответа, обе печатаются:
  choice — как ответила модель (то, что видит продукт);
  argmax — самый вероятный вариант из `probabilities`.
Разница обычно в один запрос; конвенция указывается рядом с каждой цифрой,
потому что «84,0 %» — это `choice`.

`--repeats N` шлёт каждый запрос N раз: `agreement` показывает, доля каких
повторов совпала с первым (считается по удавшимся повторам), поэтому
недетерминизм модели виден отдельно от ошибок сети и тарифа.

Артефакт перезаписывается атомарно после каждого запроса: падение на середине
оставляет все досчитанные строки, а `finished_at: null` говорит, что прогон не
дошёл до конца. Ответ модели, который не разбирается (`c15` вне top, чужой
формат), — строка `error` в повторе, а не падение прогона.
"""

import argparse
import datetime
import hashlib
import json
import math
import os
import pathlib
import time
import urllib.error
import urllib.request

DEFAULT_MODEL = "perplexity/pplx-decider-v1.3:free"
API = "https://openrouter.ai/api/alpha/decisions"
RETRY_STATUS = (429, 500, 502, 503, 529)


def api_key():
    if os.environ.get("OPENROUTER_API_KEY"):
        return os.environ["OPENROUTER_API_KEY"]
    auth = pathlib.Path.home() / ".local/share/opencode/auth.json"
    return json.loads(auth.read_text())["openrouter"]["key"]


def file_sha256(path):
    """sha256 файла, из которого считали: артефакт сам говорит, что прочитан."""
    return hashlib.sha256(pathlib.Path(path).read_bytes()).hexdigest()


def cosine(a, b):
    dot = sum(x * y for x, y in zip(a, b))
    na = math.sqrt(sum(x * x for x in a))
    nb = math.sqrt(sum(y * y for y in b))
    return dot / (na * nb + 1e-9)


def wilson(k, n, z=1.96):
    """Интервал Уилсона: доля при малом n без нормального приближения."""
    if not n:
        return 0.0, 0.0
    p = k / n
    d = 1 + z * z / n
    c = (p + z * z / (2 * n)) / d
    h = z * math.sqrt(p * (1 - p) / n + z * z / (4 * n * n)) / d
    return max(0.0, c - h), min(1.0, c + h)


def ask(key, body, stats, attempts=4, net_attempts=2):
    """Возвращает разобранный ответ целиком. 429/5xx повторяются до `attempts`,
    сеть — до `net_attempts`; 4xx кроме 429 уходит наружу сразу. Исчерпанные
    повторы тоже уходят наружу — вызывающий помечает запрос `error`, а не теряет."""
    payload = json.dumps(body).encode()
    net = 0
    for i in range(attempts):
        req = urllib.request.Request(
            API, data=payload,
            headers={"Authorization": f"Bearer {key}", "Content-Type": "application/json"})
        try:
            with urllib.request.urlopen(req, timeout=120) as r:
                return json.load(r)
        except urllib.error.HTTPError as e:      # раньше URLError: HTTPError — его подкласс
            if e.code not in RETRY_STATUS or i == attempts - 1:
                raise
            retry = 5 * (i + 1)
        except urllib.error.URLError:
            net += 1
            if net >= net_attempts:
                raise
            retry = 5 * net
        stats["retries"] += 1
        stats["retry_sleep_s"] += retry
        time.sleep(retry)
    raise AssertionError("unreachable")


def criterion(key, cands):
    """Индекс критерия `cNN` в пределах top; мусор от модели — ValueError."""
    i = int(key[1:])
    if not key.startswith("c") or not 0 <= i < len(cands):
        raise ValueError(f"критерий {key!r} вне top-{len(cands)}")
    return i


def decode(ans, cands):
    """Разбор ответа модели; невалидный `choice` — строка error, а не падение
    всего прогона (ответ может нести `c15` вне top или чужой формат)."""
    try:
        choice = ans["choice"]
        probs = ans.get("probabilities") or {choice: 1.0}
        ch, am = cands[criterion(choice, cands)], cands[criterion(max(probs, key=probs.get), cands)]
        return {"choice": f"{ch[1]}/{ch[2]}", "argmax": f"{am[1]}/{am[2]}",
                "confidence": ans.get("confidence"), "probabilities": probs}
    except (KeyError, TypeError, ValueError, IndexError) as e:
        return {"error": f"bad answer: {e!r}: {json.dumps(ans, ensure_ascii=False)[:200]}"}


def write_out(out, meta):
    """Атомарно и после каждого запроса: падение на середине не теряет строки
    и не оставляет полу-JSON."""
    tmp = out.with_suffix(out.suffix + ".tmp")
    tmp.write_text(json.dumps(meta, ensure_ascii=False, indent=1))
    os.replace(tmp, out)


def add_usage(total, usage):
    """Сумма числовых полей usage (input/output_tokens, cost); вложенное не трогаем."""
    for k, v in (usage or {}).items():
        if isinstance(v, (int, float)) and not isinstance(v, bool):
            total[k] = total.get(k, 0) + v
    if usage:
        total["cost_details"] = usage.get("cost_details", total.get("cost_details"))


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--vectors", required=True)
    ap.add_argument("--out", required=True)
    ap.add_argument("--model", default=DEFAULT_MODEL)
    ap.add_argument("--top", type=int, default=30)
    ap.add_argument("--repeats", type=int, default=1)
    ap.add_argument("--force", action="store_true", help="перезаписать существующий --out")
    ap.add_argument("--descriptions", default=None,
                    help="JSON каталога описаний; по умолчанию берётся снимок репозитория")
    a = ap.parse_args()
    if a.repeats < 1:
        ap.error(f"--repeats должен быть >= 1, получено {a.repeats}")

    out = pathlib.Path(a.out)
    if out.exists() and not a.force:
        ap.error(f"{out} существует; --force, если перезапись осознанна")

    root = pathlib.Path(__file__).resolve().parents[2]
    cat_path = a.descriptions or str(root / "internal/mcpserver/testdata/search_catalog.json")
    desc = {(t["server"], t["command"]): " ".join(t.get("description", "").split())[:220]
            for t in json.loads(pathlib.Path(cat_path).read_text())}

    data = json.loads(pathlib.Path(a.vectors).read_text())
    key = api_key()
    tools = data["tools"]
    vectors_sha = file_sha256(a.vectors)     # один раз: снимок пишется после каждого запроса
    catalog_sha = file_sha256(cat_path)

    stats = {"retries": 0, "retry_sleep_s": 0}
    usage_total = {}
    models = set()
    started = datetime.datetime.now(datetime.timezone.utc).isoformat(timespec="seconds")

    rows = []

    def snapshot(finished):
        """Снимок артефакта: пишется после каждого запроса, `finished_at` — null,
        пока прогон идёт."""
        clean = [r for r in rows if "choice" in r]
        stable = sum(r["agreement"] == 1.0 for r in clean)
        return {
            "model": a.model,
            "model_requested": a.model,
            "model_returned": sorted(m for m in models if m),
            "model_changed": len(models) > 1,
            "vectors_sha256": vectors_sha,
            # хеш входов есть только в векторах от vectors.py; в старом файле его нет,
            # и подменять его хешем самого файла нельзя — это разные вещи
            "inputs_sha256": data.get("inputs_sha256"),
            "inputs_sha256_absent": data.get("inputs_sha256") is None,
            "catalog_sha256": catalog_sha,
            "top": a.top,
            "repeats": a.repeats,
            "started_at": started,
            "finished_at": finished,
            "retries": stats["retries"],
            "retry_sleep_s": stats["retry_sleep_s"],
            "usage": usage_total,
            "hit1_choice": sum(r["choice"] == r["want"] for r in clean),
            "n": len(rows),
            "stable": stable,
            "unstable": len(clean) - stable,
            "errors": sum(r["errors"] for r in rows),
            "rows": rows,
        }

    for query, want, lang, vec in data["queries"]:
        scored = sorted(((cosine(vec, v), s, n) for s, n, v in tools), key=lambda x: -x[0])
        cands = scored[: a.top]
        criteria = {f"c{i:02d}": f"{s}/{n} — {desc.get((s, n), '')}" for i, (_, s, n) in enumerate(cands)}
        body = {
            "model": a.model,
            "state": f"An agent needs one tool out of the catalogue. Request: {query}",
            "questions": {"pick": {
                "type": "choice",
                "instructions": "Pick the single tool that performs the request.",
                "criteria": criteria,
            }},
        }

        reps = []
        for _ in range(a.repeats):
            try:
                resp = ask(key, body, stats)
            except urllib.error.HTTPError as e:
                reps.append({"error": f"HTTP {e.code}: {e.reason}"})
                continue
            except urllib.error.URLError as e:
                reps.append({"error": f"network: {e.reason}"})
                continue
            pick = decode(resp.get("answers", {}).get("pick") or {}, cands)
            pick["model"] = resp.get("model")
            models.add(resp.get("model"))
            add_usage(usage_total, resp.get("usage"))
            reps.append(pick)

        ok = [r for r in reps if "error" not in r]
        row = {"query": query, "lang": lang, "want": want, "choices": reps,
               "errors": len(reps) - len(ok)}
        if ok:
            row.update(choice=ok[0]["choice"], argmax=ok[0]["argmax"],
                       confidence=ok[0]["confidence"],
                       agreement=sum(r["choice"] == ok[0]["choice"] for r in ok) / len(ok))
        rows.append(row)
        write_out(out, snapshot(None))
        print(f"{lang} {'HIT' if row.get('choice') == want else 'no '} want={want} "
              f"choice={row.get('choice')} argmax={row.get('argmax')} "
              f"conf={row.get('confidence')} agreement={row.get('agreement')} "
              f"errors={row['errors']}")

    finished = datetime.datetime.now(datetime.timezone.utc).isoformat(timespec="seconds")

    def line(label, k, n):
        lo, hi = wilson(k, n)
        print(f"{label}: {k}/{n} = {100 * k / n:.1f}% (Wilson [{100 * lo:.1f}; {100 * hi:.1f}])"
              if n else f"{label}: 0/0")

    def report(field):
        for lang in ("en", "ru"):
            sub = [r for r in rows if r["lang"] == lang and field in r]
            line(f"{lang} {field}", sum(r[field] == r["want"] for r in sub), len(sub))
        sub = [r for r in rows if field in r]
        line(f"all {field}",
             sum(r[field] == r["want"] for r in sub), len(sub))

    report("choice")
    report("argmax")
    clean = [r for r in rows if "choice" in r]
    stable = [r for r in clean if r["agreement"] == 1.0]
    shaky = [r for r in clean if r["agreement"] < 1.0]
    for name, sub in (("agreement==1.0", stable), ("unstable", shaky)):
        for field in ("choice", "argmax"):
            line(f"{name} {field}", sum(r[field] == r["want"] for r in sub), len(sub))
    for r in shaky:
        picks = [c.get("choice") or c["error"] for c in r["choices"]]
        print(f"  unstable {r['lang']} want={r['want']} agreement={r['agreement']:.2f} "
              f"choices={picks}")

    rep_hits = sum(c.get("choice") == r["want"] for r in clean for c in r["choices"])
    rep_n = sum(len(r["choices"]) for r in clean)
    line("choice по всем повторам", rep_hits, rep_n)
    errs = sum(r["errors"] for r in rows)
    if errs:
        print(f"errors: {errs}/{len(rows) * a.repeats} повторов выпало из знаменателя")
    if len(models) > 1:
        print(f"WARNING model_returned менялась внутри прогона: {sorted(models)}")
    print(f"model requested={a.model} returned={sorted(m for m in models if m)}")
    print(f"usage {json.dumps(usage_total, ensure_ascii=False)}")
    print(f"retries {stats['retries']}, паузы {stats['retry_sleep_s']} с")

    meta = snapshot(finished)
    write_out(out, meta)
    print(f"{a.out}: {meta['hit1_choice']}/{len(clean)} (choice), unstable {meta['unstable']}/{len(clean)}, "
          f"inputs_sha256 {str(meta['inputs_sha256'])[:16]}")


if __name__ == "__main__":
    main()
