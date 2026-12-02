# Предложение 0005: мультиязычный поиск (треки A и B)

Архив. План отложен владельцем 2026-12-02 («записать в план на будущее»).
Номер `0005`, а не `0004`: `0004-agentbench-v2.md` уже занят веткой `feat/agent-adoption`.
Провенанс: сессия оркестрации поиска, research — explorer `ses_dc9ecc2d3ffe`;
оригинал `/tmp/opencode/search-i18n-plan.md` (снят при уборке 2026-12-02).
Числа ниже — на дату замера: Hit@1 en 69 %, ru 0 %, id 100 %.

---

# План на будущее: мультиязычный поиск mcprig (треки A и B)

Статус: ОТЛОЖЕН (владелец 2026-12-02: «запиши в план на будущее»). Research: explorer ses_dc9ecc2d3ffe, отчёт /tmp/opencode/hermes-verify/.. (search-i18n). Knowledge: «Мультиязычный BM25 mcprig: ГЛАВНЫЙ реframe».

## Главный вывод (определяет план)
Провал RU-запросов — НЕ проблема стеммера. Каталог search_catalog.json: 0/872 кириллических описаний; RU-запросы кросс-языковые (RU query → EN каталог). BM25 суммирует только токены df>0 (search.go:1099-1101) → кириллический токен = 0. RU Snowball-стеммер НЕ изменит RU Hit@1. Замерено: en 69%, ru 0%, id 100% (латинские заимствования).

ДВЕ разные задачи:
- A: не-английский КАТАЛОГ (описания серверов RU/DE/ZH) → мультиязычный лексический анализатор.
- B: не-английский ЗАПРОС к EN-каталогу (реальная боль) → лексикой НЕ лечится, только многоязычный dense (Vespa/Qdrant подтверждают).

## Трек A — мультиязычный лексический анализатор (общая фича)
Что: заменить English-only stemmer (search.go:1230-1244) + stop-words (:1196-1199) на language-aware анализатор.
Как:
- Нормализация x/text NFC/NFKC + диакритика + full-width CJK.
- Скрипт по unicode.In: Han/Hiragana/Katakana/Hangul → биграммы; Cyrillic/Latin/Arabic → слова.
- Snowball-стеммер по языку СЕРВЕРА + stop-words (stopwords-iso). Язык — один раз на сервер по конкатенации описаний (whatlanggo whitelist, длинный текст надёжен), кэш. На запросе — только скрипт (детекция на коротких строках ненадёжна).
- Симметрия: одна analyze() для docs и query.
- Кэш токенов каталога по отпечатку (образец embCache search.go:409).
- Конфиг search.languages whitelist (как Qdrant).
Зависимости: blevesearch/snowballstem (BSD-3, 19 яз, 68КБ, no cgo) + stopwords-iso (MIT, 58 яз, 170КБ go:embed) + whatlanggo (MIT, 246КБ) + x/text (уже indirect v0.43.0). Бинарь +~0.5МБ.
Производительность: Snowball ~350-550нс/токен vs 8.8нс; ~19мс/поиск без кэша, ~0 с кэшем (кэш обязателен).
Усилие: 4-6 дней (анализатор 1.5, snowball+язык+кэш 1.5, не-EN фикстуры+eval 1.5-2, доки 0.5).
Предел: лечит ТОЛЬКО не-EN каталог, НЕ кросс-язык.
Риски: смена анализатора меняет eval-числа (перемерить+доки); CJK-биграммы раздувают длину (BM25 b штрафует); неверный стеммер портит (DE Haus→Hau).

## Трек B — кросс-язык через dense (реальная боль, без нового кода)
Что: dense-слой УЖЕ в продукте (config.go:819-833 Search, общий, endpoint любой OpenAI-совместимый, НЕ environment-specific). Замерить многоязычные модели + доки.
Как: многоязычная модель (BGE-M3 / multilingual-e5-large / Cohere embed-multilingual-v3) эмбеддит RU query и EN description в одно семантическое пространство → cosine матчит через языки. Docs как name+server+description (search.go:575), query сырой (:672); cosine≥0.2 (:52), топ-30, RRF k=60 (:368). BM25 остаётся для точных имён.
Что делать: прогнать TestDenseEval (MCPRIG_EVAL_VECTORS=<файл> go test ./internal/mcpserver -run TestDenseEval -v) на 2-3 моделях, замер RU Hit@1/Hit@5, выбрать; проверить mergePool не режет dense при пустой лексике + searchMinCosine не отсекает кросс-язык; доки «кросс-язык = dense».
Расходы: 1 сетевой вызов/поиск (~8с таймаут), прогрев батчами 64 (≤5мин), vector_cache; нужен embeddings-endpoint + многоязычная модель (выбор развёртывания). Усилие ~1-2 дня (замер без кода + доки).
Данные: pplx-embed-v1-0.6b дал RU 30%Hit@1/70%Hit@5 (слабая, `docs/history/proposals/0003-agent-adoption.md:183-196`, ветка `feat/agent-adoption` — в этом архиве файла нет); нормальные многоязычные не мерились.

## Порядок
1. Сначала исправить причинную ошибку docs/en/agentbench-arms.md:320-324 (RU 0% приписан English-only стеммеру — ЛОЖНО, это кросс-язык). Иначе следующий агент снова пойдёт делать RU-стеммер.
2. Трек B (реальная боль) — замер моделей + доки.
3. Трек A — если в продукте есть/будут не-английские каталоги.
Треки дополняют друг друга (индустрия держит оба: Bleve/Vespa/Qdrant/Meilisearch).

## Источники
Qdrant fastembed/sparse/bm25.py (18 яз, Snowball один язык, no detection, symmetric); qdrant multilingual.rs (charabia+whatlang+vaporetto, whitelist); issues #8595/#11581. Vespa linguistics (cross-lingual OOTB нет). Go: blevesearch/snowballstem, kljensen/snowball (7 яз), snowballstem/snowball (39 алгоритмов Go-кодогенерация), stopwords-iso, whatlanggo, lingua-go (1.8ГБ RAM — против), CJK-биграммы (Bleve cjk). HF discussion#6 недоступен с хоста (TLS).