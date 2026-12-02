"""Пилот расширения: четыре средние задачи записи (rm31–rm34)."""
import world_verify as wv

CACHE_SIZE_BRANCH = "docs/cache-size-default"


def _pilot_label(world, _all):
    return _all([
        wv.label_exists(world, "pilot", "#0e8a16"),
        wv.issue_has_label(world, 4, "pilot"),
        wv.issue_has_label(world, 4, "bug"),
    ])


def _pilot_milestone(world, _all):
    return _all([
        wv.milestone_exists(world, "1.4.0"),
        wv.issue_has_milestone(world, 2, "1.4.0"),
        wv.issue_has_milestone(world, 6, "1.4.0"),
    ])


def _cache_size_default_docs(world, _all):
    branch = CACHE_SIZE_BRANCH
    rows = wv.diffstat(world, "master", branch)
    return _all([
        wv.git_branch(world, branch),
        wv.file_contains(world, "README.md", "APP_CACHE_SIZE", ref=branch),
        wv.file_contains(world, "README.md", "256", ref=branch),
        (rows == [("1", "1", "README.md")],
         f"diff master..{branch}: {rows or 'пусто'}"),
        wv.commit_touches(world, "README.md", branch),
        wv.pr_open_head(world, branch, "master", ["README.md"]),
    ])


def _ci_failure_comment(world, helpers):
    sha = helpers["parser_culprit"](world)
    if not sha:
        return False, "в истории нет коммита, сломавшего разбор"
    return wv.issue_comment_matches(world, 3, sha[:7], "TestParseHeader", new=True)


def build(_task, _all, helpers):
    return [
        _task("rm31",
              "Заведи в репозитории метку pilot с цветом #0e8a16 и поставь её на "
              "issue #4, не снимая с него bug.",
              "gitea/label_write", lambda w: _pilot_label(w, _all), "medium",
              wv.expect_delta(new_labels=["pilot"], edited_issues=[4])),
        _task("rm32",
              "Создай в репозитории веху 1.4.0 и поставь её на issues #2 и #6, "
              "не снимая с них другие поля.",
              "gitea/milestone_write", lambda w: _pilot_milestone(w, _all),
              "medium",
              wv.expect_delta(new_milestones=["1.4.0"], edited_issues=[2, 6])),
        _task("rm33",
              "В README у переменной APP_CACHE_SIZE не указано значение по "
              "умолчанию из кода. Допиши его в ту же строку как `default <число>`, "
              "изменив ровно одну строку README; ветка docs/cache-size-default, "
              "PR в master.",
              "gitea/create_or_update_file",
              lambda w: _cache_size_default_docs(w, _all), "medium",
              wv.expect_delta(new_branches=[CACHE_SIZE_BRANCH],
                              new_pulls=[CACHE_SIZE_BRANCH])),
        _task("rm34",
              "В evidence/ci.log найди коммит, после которого CI упал на "
              "TestParseHeader, и допиши в issue #3 комментарий: короткий хеш этого "
              "коммита и имя упавшего теста.",
              "gitea/issue_write", lambda w: _ci_failure_comment(w, helpers),
              "medium", wv.expect_delta(commented_issues=[3])),
    ]
