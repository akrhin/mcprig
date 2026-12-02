#!/usr/bin/env python3
"""Драйвер 600-парного прогона: возобновление и фиксация бинарей.

Предрегистрация — docs/history/agentbench-600pair-prereg-2026-11-27.md: один
вызов `bench.py run --only <id>` на задачу, 600 вызовов подряд под одним `$OUT`,
порядок — манифест `order.txt`.

Что делает драйвер:

- пишет манифест попытки `$OUT/attempts/<ts>.json`: старт, sha256 обоих бинарей,
  sha256 манифеста порядка, что пропущено и что предстоит;
- сверяет порядок и бинари с прошлыми попытками (`$OUT/order.sha256`,
  `$OUT/binaries.sha256`) — расхождение это отказ, а не «продолжим как-нибудь»;
- пропускает задачу, если под `$OUT/runs/*/` уже есть полная пара её строк
  (оба плеча, у обеих есть вердикт) с теми же бинарями: возобновление идёт с
  первой незавершённой задачи, а не с начала;
- пару с `timeout`/`unverified` хотя бы в одном плече записывает как
  исключённую (prereg, «Правило исключения пар») и идёт к следующей задаче:
  таймаут задачи — данные, а не поломка стенда, и такую пару не перегоняют;
- отказывается продолжать, если под `$OUT` есть прогоны других бинарей или
  каталог с прогонами без записи бинарей: сводка по разным бинарям не считается;
- останавливается на первой упавшей ячейке (код возврата bench не 0,
  `failed_cells` не пуст, строк не две или плечо не дало ни вердикта, ни
  исключения) и дальше не идёт.

    python3 tools/agentbench/run_600.py --out "$OUT" --order order.txt \\
        --baseline mcprig-baseline --improved mcprig-improved

Коды возврата: 0 — порядок пройден; 2 — отказ до прогонов; 3 — остановка на
упавшей ячейке.
"""
from __future__ import annotations

import argparse
import glob
import hashlib
import json
import os
import subprocess
import sys
import time

import stats

SEED = 20261119
MODELS = "opencode-go/deepseek-v4.1-flash"
ARMS = "baseline,improved"
# Предрегистрация 600 пар фиксирует verifier_sha256: сводка по разным проверкам
# не считается. Значение — хеш VERIFIER_FILES на коммите драйвера; правится
# вместе с prereg (docs/history/agentbench-600pair-prereg-2026-11-27.md).
VERIFIER_SHA256 = "9612c52245540d570b59f12883c51004261f08b29cfbd65f814fa46700936234"


class Refused(RuntimeError):
    """Прогон нельзя продолжать: условия не те или каталог не проверить."""


def iso():
    return time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())


def sha256_file(path):
    digest = hashlib.sha256()
    with open(path, "rb") as fh:
        for chunk in iter(lambda: fh.read(1 << 20), b""):
            digest.update(chunk)
    return digest.hexdigest()


def read_json(path):
    try:
        with open(path, encoding="utf-8") as fh:
            data = json.load(fh)
    except (OSError, json.JSONDecodeError):
        return None
    return data if isinstance(data, dict) else None


def read_jsonl(path):
    rows = []
    try:
        with open(path, encoding="utf-8") as fh:
            for line in fh:
                line = line.strip()
                if not line:
                    continue
                try:
                    rows.append(json.loads(line))
                except json.JSONDecodeError:
                    pass  # битая строка не даёт полной пары: задачу прогонят заново
    except OSError:
        pass
    return rows


def read_order(path):
    """600 id из манифеста порядка; повторы — ошибка манифеста, а не 601-й вызов."""
    with open(path, encoding="utf-8") as fh:
        ids = [line.strip() for line in fh if line.strip()]
    seen, dup = set(), set()
    for task in ids:
        if task in seen:
            dup.add(task)
        seen.add(task)
    if dup:
        raise ValueError("в порядке повторяются задачи: " + ", ".join(sorted(dup)))
    return ids


def measured(row):
    """Строка — измерение: вердикт есть, стенд не упал. Правило — stats.run_ok.

    Падение агента (`exit_code != 0`, `failure_kind = "agent"`) несёт вердикт
    «неудача» и пару не разрывает (prereg, «Падения агента»); из пары выходят
    только `unverified`, `timeout` и отказ стенда.
    """
    return stats.run_ok(row) is not None


def complete_pair(rows, task):
    """Оба плеча задачи отработали чисто — задачу при возобновлении не гоняем."""
    arms = {r.get("arm") for r in rows if r.get("task_id") == task and measured(r)}
    return {"baseline", "improved"} <= arms


def pair_exclusion(rows, task):
    """Причины исключения пары задачи: [{"arm", "reason"}], [] — пара не исключена.

    Правило prereg 600: пара исключается целиком, если хотя бы в одном плече
    `timeout` или `unverified`; оба плеча при этом должны быть строками.
    Пара с недостающей строкой не исключена, а неполна — её перегоняют.
    Отказ стенда (`harness`) и обрыв тоже не исключение: это поломка прибора.
    """
    rows = [r for r in rows if r.get("task_id") == task]
    arms = {r.get("arm"): r for r in rows}
    if len(rows) != 2 or set(arms) != {"baseline", "improved"}:
        return []
    out = []
    for arm in ("baseline", "improved"):
        row = arms[arm]
        if measured(row):
            continue
        reason = stats.exclusion_reason(row)
        if reason is None:
            return []
        out.append({"arm": arm, "reason": reason})
    return out


def pair_resolved(rows, task):
    """Пара закрыта данными: вердикт в обоих плечах или исключение по prereg."""
    return complete_pair(rows, task) or bool(pair_exclusion(rows, task))


def excluded_pairs(run_dir, task):
    """Исключения пары в каталоге — то, что попытка записывает в манифест."""
    return pair_exclusion(read_jsonl(os.path.join(run_dir, "runs.jsonl")), task)


def summary_binaries(data):
    """sha256 бинарей из summary.json; None — если они не записаны."""
    if not isinstance(data, dict):
        return None
    hashes = data.get("hashes") if isinstance(data.get("hashes"), dict) else {}
    bins = hashes.get("binary_sha256") or data.get("binary_sha256")
    if not isinstance(bins, dict) or not bins:
        return None
    return {str(name): str(sha) for name, sha in bins.items()}


def summary_verifier(data):
    """verifier_sha256 из summary.json; None — если хеш не записан."""
    if not isinstance(data, dict):
        return None
    hashes = data.get("hashes") if isinstance(data.get("hashes"), dict) else {}
    value = hashes.get("verifier_sha256") or data.get("verifier_sha256")
    return str(value) if isinstance(value, str) and value else None


def summary_taint(data):
    """Почему прогон не чист: уборка/битые строки/снимок мира — не измерение.

    bench.py выходит кодом 2 на этих полях; возобновление обязано видеть их и в
    summary, иначе каталог с cleanup_errors считался бы готовой парой.
    """
    if not isinstance(data, dict):
        return "summary.json не прочитан"
    if data.get("failed_cells"):
        return "ячейка упала"
    for key in ("cleanup_errors", "scrub_errors"):
        if data.get(key):
            return f"{key}: {len(data[key])}"
    if data.get("bad_lines"):
        return f"битые строки: {data['bad_lines']}"
    for key in ("world_snapshot_runs", "reap_left_runs"):
        if data.get(key):
            return f"{key}: {data[key]}"
    return None


def attempt_taint(out_dir):
    """Записи попыток о проблемах каталога: basename -> (задача, код не 0, причина).

    Это мнение кода, который останавливался на задаче; plan сверяет его с
    текущими правилами, потому что причина могла устареть.
    """
    tainted = {}
    for path in glob.glob(os.path.join(out_dir, "attempts", "*.json")):
        data = read_json(path)
        for row in (data or {}).get("ran") or []:
            if not isinstance(row, dict):
                continue
            name = os.path.basename(str(row.get("dir") or ""))
            if not name:
                continue
            if row.get("exit") not in (0, None) or row.get("error"):
                tainted[name] = (str(row.get("task") or ""),
                                 row.get("exit") not in (0, None),
                                 f"вызов вернул {row.get('exit')}"
                                 + (f": {row['error']}" if row.get("error") else ""))
    return tainted


def scan_runs(out_dir):
    """Каталоги прогонов под $OUT: строки, бинари, признак упавшей/грязной ячейки."""
    tainted_calls = attempt_taint(out_dir)
    found = []
    for path in sorted(glob.glob(os.path.join(out_dir, "runs", "*", "runs.jsonl"))):
        run_dir = os.path.dirname(path)
        data = read_json(os.path.join(run_dir, "summary.json"))
        found.append({
            "dir": run_dir,
            "rows": read_jsonl(path),
            "binaries": summary_binaries(data),
            "verifier": summary_verifier(data),
            "failed": bool((data or {}).get("failed_cells")),
            "tainted": summary_taint(data),
            "call_taint": tainted_calls.get(os.path.basename(run_dir)),
        })
    return found


def plan(order, runs, binaries, args=None):
    """(todo, skipped). Смешение бинарей/проверок и непроверяемые каталоги — отказ.

    Запись попытки о проблеме каталога перепроверяется текущими правилами
    (`check_cell`): остановка прежнего кода не должна перегонять пару, которую
    текущий код считает полной. `args=None` — сверка условий пропускается.
    """
    for run in runs:
        if not run["rows"]:
            continue  # упавший до прогонов каталог: задач в нём нет
        if run["binaries"] is None:
            raise Refused(
                f"каталог {run['dir']} с прогонами без записи бинарей в summary.json: "
                "чем он мерил, не проверить — разберите каталог и повторите")
        if run["binaries"] != binaries:
            raise Refused(
                f"каталог {run['dir']} писан другими бинарями "
                f"({json.dumps(run['binaries'], sort_keys=True)}), а прогон идёт с "
                f"{json.dumps(binaries, sort_keys=True)}: сводка по разным бинарям "
                "не считается — уберите чужие каталоги из $OUT")
        if VERIFIER_SHA256 and run["verifier"] and run["verifier"] != VERIFIER_SHA256:
            raise Refused(
                f"каталог {run['dir']} писан другим verifier_sha256 "
                f"({run['verifier']}), а предрегистрация фиксирует {VERIFIER_SHA256}: "
                "проверки менялись — сводка несравнима")
    todo, skipped = [], []
    for task in order:
        done = [r for r in runs if pair_measurable(r, task, binaries, args)]
        if done:
            skipped.append({"task": task, "dir": os.path.basename(done[-1]["dir"])})
        else:
            todo.append(task)
    return todo, skipped


def pair_measurable(run, task, binaries, args):
    """Каталог закрывает пару задачи: строки чистые и запись попытки не осуждает."""
    if run["binaries"] != binaries or run["failed"] or run["tainted"]:
        return False
    if not pair_resolved(run["rows"], task):
        return False
    call = run.get("call_taint")
    if not call:
        return True
    call_task, call_failed, _ = call
    if call_failed or call_task != task:
        return False
    return check_cell(run["dir"], task, binaries, args) is None


def write_manifest(path, manifest):
    tmp = path + ".tmp"
    with open(tmp, "w", encoding="utf-8") as fh:
        json.dump(manifest, fh, ensure_ascii=False, indent=1)
    os.replace(tmp, path)


def check_recorded_order(out_dir, order_path, order_sha):
    """Возобновление — только с тем же манифестом порядка (предрегистрация)."""
    path = os.path.join(out_dir, "order.sha256")
    if not os.path.exists(path):
        with open(path, "w", encoding="utf-8") as fh:
            fh.write(f"{order_sha}  {os.path.abspath(order_path)}\n")
        return
    with open(path, encoding="utf-8") as fh:
        recorded = fh.read().split()
    if recorded and recorded[0] != order_sha:
        raise Refused(
            f"манифест порядка в {out_dir} другой (sha256 {recorded[0]}, а у "
            f"{order_path} {order_sha}): порядок менялся — продолжать нельзя")


def check_recorded_binaries(out_dir, binaries, baseline, improved):
    """Смена бинаря между попытками — отказ: $OUT уже мерил другими."""
    path = os.path.join(out_dir, "binaries.sha256")
    if not os.path.exists(path):
        with open(path, "w", encoding="utf-8") as fh:
            fh.write(f"{binaries['baseline']}  {baseline}\n")
            fh.write(f"{binaries['improved']}  {improved}\n")
        return
    with open(path, encoding="utf-8") as fh:
        recorded = {line.split()[0] for line in fh if line.strip()}
    if recorded != set(binaries.values()):
        raise Refused(
            f"в {out_dir}/binaries.sha256 записаны другие бинари "
            f"({', '.join(sorted(recorded))}), а прогон идёт с "
            f"({', '.join(sorted(set(binaries.values())))}): новый $OUT или разбор")


def conditions_of(args, order):
    """Условия замеров: порядок/количество, модель, агент, seed и режим проверки."""
    return {"order_n": len(order),
            "models": [m.strip() for m in str(args.models).split(",") if m.strip()],
            "agent": args.agent, "seed": args.seed, "verify": "world",
            "tasks": "real", "reps": 1, "task_timeout": args.task_timeout}


def check_recorded_conditions(out_dir, conditions):
    """Модель/seed/агент/количество задач между попытками — отказ при смене."""
    path = os.path.join(out_dir, "conditions.json")
    if not os.path.exists(path):
        with open(path, "w", encoding="utf-8") as fh:
            json.dump(conditions, fh, ensure_ascii=False, indent=1, sort_keys=True)
        return
    data = read_json(path)
    if not isinstance(data, dict):
        raise Refused(f"{path} не читается: условия прошлых попыток не проверить")
    diff = [key for key in sorted(set(conditions) | set(data))
            if conditions.get(key) != data.get(key)]
    if diff:
        raise Refused(
            f"в {path} другие условия замеров ({', '.join(diff)}): "
            f"было {json.dumps({k: data.get(k) for k in diff}, ensure_ascii=False)}, "
            f"стало {json.dumps({k: conditions.get(k) for k in diff}, ensure_ascii=False)}")


def check_provenance(data, args):
    """summary.json мерил ту же модель/агент/seed/режим, что и драйвер.

    Поля отсутствуют в подставных summary — тогда проверить нечем и проверка
    пропускается; в реальном summary bench.py они есть.
    """
    cfg = (data or {}).get("config")
    if not isinstance(cfg, dict):
        return None
    want = conditions_of(args, [])
    pairs = (("models", cfg.get("models"), want["models"]),
             ("agent", cfg.get("agent"), want["agent"]),
             ("seed", cfg.get("seed"), want["seed"]),
             ("verify", cfg.get("verify"), want["verify"]),
             ("tasks", cfg.get("tasks"), want["tasks"]))
    for name, got, expected in pairs:
        if got is not None and got != expected:
            return f"summary.json: {name} {got!r}, а прогон {expected!r}"
    return None


def bench_cmd(args, task):
    return [sys.executable, args.bench, "run",
            "--servers", "3", "--profiles", "light", "--arms", ARMS,
            "--models", args.models, "--agent", args.agent, "--verify", "world",
            "--tasks", "real", "--seed", str(args.seed), "--only", task,
            "--reps", "1", "--task-timeout", str(args.task_timeout),
            "--jobs", "1", "--out", os.path.abspath(args.out)]


def check_cell(run_dir, task, binaries, args=None):
    """Итог вызова bench: строки на месте, задача та, бинари/проверки те же.

    `args=None` — сверять условия (модель/seed/агент) не с чем, остальные
    проверки те же.
    """
    data = read_json(os.path.join(run_dir, "summary.json"))
    failed = (data or {}).get("failed_cells") or {}
    if failed:
        return "ячейка упала: " + json.dumps(failed, ensure_ascii=False)[:500]
    taint = summary_taint(data)
    if taint:
        return f"прогон не чист: {taint}"
    rows = read_jsonl(os.path.join(run_dir, "runs.jsonl"))
    if len(rows) != 2:
        return f"строк в runs.jsonl {len(rows)}, а не 2"
    if any(r.get("task_id") != task for r in rows):
        return f"в runs.jsonl не только задача {task}"
    if not complete_pair(rows, task) and not pair_exclusion(rows, task):
        return "пара неполная: у плеча нет вердикта"
    if summary_binaries(data) != binaries:
        return "summary.json записал другие бинари"
    if VERIFIER_SHA256 and summary_verifier(data) not in (None, VERIFIER_SHA256):
        return (f"summary.json записал другой verifier_sha256 "
                f"({summary_verifier(data)})")
    if args is None:
        return None
    return check_provenance(data, args)


def run_attempt(args, binaries, manifest_path, manifest):
    out_dir = os.path.abspath(args.out)
    before = set(glob.glob(os.path.join(out_dir, "runs", "*")))
    todo = manifest["pending"]
    env = dict(os.environ, MCPRIG_BASELINE=os.path.abspath(args.baseline),
               MCPRIG_IMPROVED=os.path.abspath(args.improved))
    for index, task in enumerate(todo, 1):
        print(f"[{index}/{len(todo)}] {task} {iso()}", flush=True)
        rc = subprocess.call(bench_cmd(args, task), env=env)
        after = set(glob.glob(os.path.join(out_dir, "runs", "*")))
        new = sorted(after - before)
        before = after
        if len(new) != 1:
            error = f"после вызова новых каталогов {len(new)}, а не 1"
        else:
            error = check_cell(new[0], task, binaries, args)
        if rc != 0:
            error = f"bench.py вернул {rc}" + (f": {error}" if error else "")
        excluded = excluded_pairs(new[0], task) if len(new) == 1 and not error else []
        manifest["ran"].append({"task": task,
                                "dir": os.path.basename(new[0]) if len(new) == 1 else "",
                                "exit": rc, "error": error, "excluded": excluded})
        if excluded:
            manifest["excluded"].extend(
                {"task": task, "dir": os.path.basename(new[0]), **item}
                for item in excluded)
            print(f"пара {task} исключена: "
                  + ", ".join(f"{i['arm']} — {i['reason']}" for i in excluded),
                  flush=True)
        manifest["pending"] = todo[index:]
        if error:
            manifest["status"] = "stopped"
            manifest["error"] = f"{task}: {error}"
            manifest["finished_at"] = iso()
            write_manifest(manifest_path, manifest)
            print(f"ОСТАНОВКА: {task}: {error}", file=sys.stderr)
            return 3
        write_manifest(manifest_path, manifest)
    manifest["pending"] = []
    manifest["status"] = "done"
    manifest["finished_at"] = iso()
    write_manifest(manifest_path, manifest)
    return 0


def main(argv=None):
    ap = argparse.ArgumentParser(description="драйвер 600-парного прогона agentbench")
    ap.add_argument("--out", required=True, help="корень прогона: runs/, attempts/")
    ap.add_argument("--order", required=True, help="манифест порядка, 600 id")
    ap.add_argument("--baseline", required=True, help="бинарь baseline")
    ap.add_argument("--improved", required=True, help="бинарь improved")
    ap.add_argument("--models", default=MODELS)
    ap.add_argument("--agent", default="build")
    ap.add_argument("--seed", type=int, default=SEED)
    ap.add_argument("--task-timeout", dest="task_timeout", type=int, default=900)
    ap.add_argument("--bench", default=os.path.join(
        os.path.dirname(os.path.abspath(__file__)), "bench.py"))
    args = ap.parse_args(argv)

    order = read_order(args.order)
    if not order:
        print("ОТКАЗ: манифест порядка пуст", file=sys.stderr)
        return 2
    for path in (args.baseline, args.improved, args.bench):
        if not os.path.exists(path):
            print(f"ОТКАЗ: нет файла {path}", file=sys.stderr)
            return 2
    order_sha = sha256_file(args.order)
    binaries = {"baseline": sha256_file(args.baseline),
                "improved": sha256_file(args.improved)}
    out_dir = os.path.abspath(args.out)
    os.makedirs(out_dir, exist_ok=True)
    attempts = os.path.join(out_dir, "attempts")
    os.makedirs(attempts, exist_ok=True)
    stamp = time.strftime("%Y%m%dT%H%M%SZ", time.gmtime())
    manifest_path = os.path.join(attempts, stamp + ".json")
    suffix = 1
    while os.path.exists(manifest_path):
        manifest_path = os.path.join(attempts, f"{stamp}-{suffix}.json")
        suffix += 1
    stamp = os.path.basename(manifest_path)[:-len(".json")]
    conditions = conditions_of(args, order)
    manifest = {
        "attempt": stamp,
        "started_at": iso(),
        "finished_at": None,
        "status": "running",
        "order": {"path": os.path.abspath(args.order), "sha256": order_sha,
                  "n": len(order)},
        "binaries": binaries,
        "conditions": conditions,
        "skipped": [],
        "pending": [],
        "ran": [],
        "excluded": [],
        "error": None,
    }
    try:
        check_recorded_order(out_dir, args.order, order_sha)
        check_recorded_binaries(out_dir, binaries, args.baseline, args.improved)
        check_recorded_conditions(out_dir, conditions)
        manifest["pending"], manifest["skipped"] = plan(
            order, scan_runs(out_dir), binaries, args)
    except Refused as exc:
        manifest["status"] = "refused"
        manifest["error"] = str(exc)
        manifest["finished_at"] = iso()
        write_manifest(manifest_path, manifest)
        print(f"ОТКАЗ: {exc}", file=sys.stderr)
        return 2
    write_manifest(manifest_path, manifest)
    print(f"попытка {stamp}: пропущено {len(manifest['skipped'])}, к прогону "
          f"{len(manifest['pending'])} (манифест {manifest_path})")
    try:
        return run_attempt(args, binaries, manifest_path, manifest)
    except KeyboardInterrupt:
        manifest["status"] = "interrupted"
        manifest["finished_at"] = iso()
        write_manifest(manifest_path, manifest)
        print("прервано: возобновление с первой незавершённой задачи", file=sys.stderr)
        return 130


if __name__ == "__main__":
    sys.exit(main())
