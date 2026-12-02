"""Пилот расширения: три лёгкие задачи чтения (rl11–rl13).

Файл грузится `tasks_real.py` по пути: каталог называется `tasks_real`, а модуль
`tasks_real.py` уже занял это имя, поэтому пакетом шарды не импортируются.
"""
import world_verify as wv


def _count_502(world, helpers):
    lines = helpers["nginx_lines"](world)
    count = sum(1 for line in lines if " 502 " in line)
    if count != 1:
        return False, f"в nginx.log {count} ответов 502 (ждали 1)"
    return wv.answer_matches(world, r"\b1\b|од(?:ин|на)\b")


def _postmortem_recovery(world):
    ok, detail = wv.evidence_contains(world, "errors stopped at 14:06",
                                      "postmortem.pdf")
    if not ok:
        return False, f"факт не подтверждён миром: {detail}"
    return wv.answer_matches(world, r"14:06")


def _parse_header_lines_callers(world):
    sites = wv.deprecated_call_sites(world, "ParseHeaderLines")
    files = sorted({site.rsplit(":", 1)[0] for site in sites})
    if len(files) != 4:
        return False, f"в мире {len(files)} файлов с вызовом ParseHeaderLines: {files}"
    missing = [name for name in files
               if not wv.answer_contains(world, name)[0]
               and not wv.answer_contains(world, name.rsplit("/", 1)[-1])[0]]
    if missing:
        return False, f"в ответе нет файлов: {missing} (нужны все: {files})"
    return True, "ответ называет все файлы: " + ", ".join(files)


def build(_task, _all, helpers):
    return [
        _task("rl11",
              "В логе nginx в evidence/ посчитай, сколько запросов завершились "
              "кодом 502. Назови только число.",
              "xerj/xerj_search", lambda w: _count_502(w, helpers),
              world_after=wv.expect_delta()),
        _task("rl12",
              "В postmortem.pdf в evidence/ сказано, когда ошибки прекратились. "
              "Назови это время.",
              "xerj/xerj_search", _postmortem_recovery,
              world_after=wv.expect_delta()),
        _task("rl13",
              "В коде bench/app (чекаут ./app) устаревшую функцию "
              "ParseHeaderLines всё ещё вызывают. Перечисли все файлы, откуда её "
              "зовут, включая тесты.",
              "serena/find_symbol", _parse_header_lines_callers,
              world_after=wv.expect_delta()),
    ]
