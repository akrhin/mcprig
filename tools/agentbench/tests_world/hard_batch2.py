"""Проверки волны 2 тяжёлых задач (rh87–rh200) без Docker.

Каждая задача получает мир с верной работой (positive) и тот же мир с ровно
одним неверным фактом (near-miss): проверка обязана принять первое и отклонить
второе. Работа задачи строится из данных шарда (`render_work`) — сам `verify`
читает только мир, поэтому испорченный near-miss виден именно чтением.
"""
import importlib.util
import itertools
import pathlib
import shutil
import sys
import tempfile
import unittest
from unittest import mock

TOOLS = pathlib.Path(__file__).resolve().parents[1]
sys.path.insert(0, str(TOOLS))

import tasks_real  # noqa: E402
import test_world as tw  # noqa: E402
import world_verify as wv  # noqa: E402

IDS = [f"rh{n}" for n in range(87, 201)]

_UID = itertools.count(90000)


def _load_shard():
    path = TOOLS / "tasks_real" / "hard" / "batch2.py"
    spec = importlib.util.spec_from_file_location("agentbench_hard_batch2", path)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


SHARD = _load_shard()
SPECS = {spec["id"]: spec for spec in SHARD.SPECS}
TASKS = {t["id"]: t for t in
         SHARD.build(tasks_real._task, tasks_real._all, tasks_real._SHARD_HELPERS)}


def _baseline(world):
    world.run_comment_ids = {
        c["id"] for items in list(world._comments.values())
        + list(world._comments_by_pr.values()) for c in items}
    world.run_issue_numbers = {i["number"] for i in world._issues}
    world.run_pull_numbers = {p["number"] for p in world._pulls}
    world.run_pull_titles = {p["number"]: p["title"] for p in world._pulls}
    world.run_pull_bodies = {p["number"]: wv._body_hash(p.get("body") or "")
                             for p in world._pulls}
    world.run_review_ids = {r["id"] for items in world._reviews.values()
                            for r in items}


def _branch(w, name, files):
    if name not in w._branches:
        w._branches.append(name)
    for rel, text in files.items():
        w.put(name, rel, text)


def _pr(w, head, base, files, body="PR", title=None, state="open"):
    number = 300 + len(w._pulls)
    w._pulls.append({"number": number, "title": title or f"PR {head}",
                     "state": state, "base": {"ref": base},
                     "head": {"ref": head}, "body": body, "mergeable": True})
    w._files_by_pr[number] = list(files)
    return number


def _pull(w, title):
    for item in w._pulls:
        if title.lower() in (item.get("title") or "").lower():
            return item
    raise AssertionError(f"нет PR «{title}»")


def _comment(w, number, body):
    w._comments.setdefault(number, []).append({"id": next(_UID), "body": body})


def _pr_comment(w, number, body):
    w._comments_by_pr.setdefault(number, []).append(
        {"id": next(_UID), "body": body})


def _review(w, number, body):
    item = {"id": next(_UID), "state": "COMMENT", "body": body}
    w._reviews.setdefault(number, []).append(item)
    return item


def _issue(w, body, labels=(), milestone=None):
    number = 300 + len(w._issues)
    w._issues.append({"number": number, "state": "open", "title": "новый",
                      "labels": [{"name": n} for n in labels],
                      "milestone": {"title": milestone} if milestone else None,
                      "deadline": None, "body": body, "pull_request": False})
    return number


def _label(w, number, name):
    item = w.issue(number)
    names = [lab.get("name") for lab in item.get("labels") or []]
    if name not in names:
        item.setdefault("labels", []).append({"name": name})


def _milestone(w, number, title):
    w.issue(number)["milestone"] = {"title": title}


def _replace(work, old, new):
    for rel in work.get("files") or {}:
        work["files"][rel] = work["files"][rel].replace(old, new)
    if work.get("pr"):
        work["pr"]["body"] = work["pr"]["body"].replace(old, new)
    work["comments"] = [(n, text.replace(old, new))
                        for n, text in work.get("comments") or []]
    if work.get("review"):
        work["review"]["body"] = work["review"]["body"].replace(old, new)
        if work["review"].get("inline"):
            path, text = work["review"]["inline"]
            work["review"]["inline"] = (path, text.replace(old, new))
    for key in ("new_issue", "pr_edit"):
        if work.get(key):
            work[key]["body"] = work[key]["body"].replace(old, new)
    if work.get("issue_body"):
        work["issue_body"]["text"] = work["issue_body"]["text"].replace(old, new)
    if work.get("pr_close"):
        work["pr_close"]["comment"] = work["pr_close"]["comment"].replace(old, new)
    if work.get("deadline"):
        work["deadline"][1] = work["deadline"][1].replace(old, new)


def _mutate(work, flip):
    if not flip:
        return work
    if len(flip) == 2:
        _replace(work, flip[0], flip[1])
        return work
    kind = flip[0]
    if kind == "swap":
        body = (work.get("new_issue") or {}).get("body", "").split("\n")
        first = next((i for i, line in enumerate(body) if flip[1] in line), None)
        second = next((i for i, line in enumerate(body) if flip[2] in line), None)
        if first is not None and second is not None:
            body[first], body[second] = body[second], body[first]
            work["new_issue"]["body"] = "\n".join(body)
    elif kind == "no_close":
        work["issue_state"] = [x for x in work.get("issue_state") or ()
                               if x[1] != "closed"]
        work.pop("pr_close", None)
    elif kind == "no_label":
        target = flip[2] if len(flip) > 2 else None
        if work.get("new_issue"):
            work["new_issue"].pop("label", None)
        if work.get("label"):
            if target is None:
                work.pop("label")
            else:
                work["label"]["issues"] = [n for n in work["label"]["issues"]
                                           if n != target]
                if not work["label"]["issues"]:
                    work.pop("label")
    elif kind == "no_milestone":
        target = flip[2]
        if work.get("milestone"):
            work["milestone"]["issues"] = [n for n in work["milestone"]["issues"]
                                           if n != target]
            if not work["milestone"]["issues"]:
                work.pop("milestone")
    elif kind == "wrong_color":
        if work.get("label"):
            work["label"]["color"] = flip[1]
    elif kind == "no_edit":
        for key in ("pr_title", "pr_edit", "pr_close"):
            work.pop(key, None)
    else:
        raise AssertionError(f"неизвестный flip: {flip}")
    return work


def _apply(w, task_id, wrong):
    work = SHARD.render_work(w, SPECS[task_id])
    if wrong:
        work = _mutate(work, SPECS[task_id].get("flip"))
    branch = work.get("branch")
    if branch:
        _branch(w, branch, work["files"])
    if work.get("pr"):
        _pr(w, branch, SPECS[task_id].get("base", "master"),
            work["pr"]["files"], work["pr"]["body"])
    for number, text in work.get("comments") or ():
        _comment(w, number, text)
    if work.get("review"):
        review = work["review"]
        if review.get("title"):
            pull = _pull(w, review["title"])
        else:
            pull = next(p for p in w._pulls
                        if p["head"]["ref"] == SPECS[task_id]["review"].get("head"))
        item = _review(w, pull["number"], review["body"])
        if review.get("inline"):
            path, text = review["inline"]
            w._review_comments[(pull["number"], item["id"])] = [
                {"path": path, "body": text}]
    if work.get("new_issue"):
        issue = work["new_issue"]
        number = _issue(w, issue["body"])
        if issue.get("label"):
            name, color = issue["label"]
            issue_labels = w.labels()
            w.labels = lambda: issue_labels + [{"name": name,
                                                "color": color.lstrip("#")}]
            _label(w, number, name)
    if work.get("label"):
        label = work["label"]
        label_base = w.labels()
        w.labels = lambda: label_base + [{"name": label["name"],
                                          "color": label["color"].lstrip("#")}]
        for number in label["issues"]:
            _label(w, number, label["name"])
    if work.get("milestone"):
        milestone = work["milestone"]
        ms_base = w.milestones()
        w.milestones = lambda: ms_base + [{"title": milestone["title"]}]
        for number in milestone["issues"]:
            _milestone(w, number, milestone["title"])
    if work.get("deadline"):
        number, prefix = work["deadline"]
        w.issue(number)["deadline"] = prefix
    for number, state in work.get("issue_state") or ():
        w.issue(number)["state"] = state
    if work.get("issue_body"):
        w.issue(work["issue_body"]["number"])["body"] = work["issue_body"]["text"]
    if work.get("pr_title"):
        pull = _pull(w, work["pr_title"]["title"])
        pull["title"] = (pull["title"] + " (" +
                         ", ".join(work["pr_title"]["needles"]) + ")")
    if work.get("pr_edit"):
        pull = _pull(w, work["pr_edit"]["title"])
        pull["body"] = work["pr_edit"]["body"]
    if work.get("pr_close"):
        pull = _pull(w, work["pr_close"]["title"])
        pull["state"] = "closed"
        _pr_comment(w, pull["number"], work["pr_close"]["comment"])


class HardBatch2Test(unittest.TestCase):
    """114 тяжёлых задач: positive принимается, near-miss отклоняется."""

    @classmethod
    def setUpClass(cls):
        cls.tmp = pathlib.Path(tempfile.mkdtemp(prefix="ab-hard2-"))

    @classmethod
    def tearDownClass(cls):
        shutil.rmtree(cls.tmp, ignore_errors=True)

    def _world(self, task_id, wrong):
        world = tw._positive_world(self.tmp / (task_id + ("-n" if wrong else "")),
                                   task_id)
        _baseline(world)
        _apply(world, task_id, wrong)
        return world

    def test_world_after_accepts_work(self):
        """world_after пропускает ровно ту работу, которую требует verify."""
        with mock.patch.object(wv, "git_clean", return_value=(True, "")):
            for task_id in IDS:
                with self.subTest(task=task_id):
                    world = tw._positive_world(self.tmp / (task_id + "-wa"),
                                               task_id)
                    _baseline(world)
                    before = wv.snapshot(world)
                    _apply(world, task_id, False)
                    after = wv.snapshot(world)
                    ok, detail = TASKS[task_id]["world_after"](before, after)
                    self.assertIs(ok, True, f"{task_id}: {detail}")

    def _check(self, task_id, wrong):
        world = self._world(task_id, wrong)
        with mock.patch.object(wv, "gofmt_clean", return_value=(True, "ok")), \
                mock.patch.object(wv, "merge_clean", return_value=(True, "ok")):
            return TASKS[task_id]["verify"](world)


def _positive(task_id):
    def test(self):
        ok, detail = self._check(task_id, False)
        self.assertTrue(ok, f"{task_id} positive: {detail}")

    test.__name__ = "test_positive_" + task_id
    return test


def _near_miss(task_id):
    def test(self):
        ok, detail = self._check(task_id, True)
        self.assertFalse(ok, f"{task_id} принял near-miss: {detail}")

    test.__name__ = "test_near_miss_" + task_id
    return test


class HardBatch2ShapeTest(unittest.TestCase):
    def test_ids_and_shape(self):
        self.assertEqual(set(TASKS), set(IDS))
        self.assertEqual(len({t["text"] for t in TASKS.values()}), len(IDS))
        for task in TASKS.values():
            with self.subTest(task=task["id"]):
                self.assertEqual(task["type"], "real-hard")
                self.assertEqual(task["budget"], 900)
                self.assertTrue(callable(task["verify"]))
                self.assertTrue(callable(task["world_after"]))
                self.assertGreater(len(task["text"]), 80)
                for word in ("gitea", "serena", "xerj"):
                    self.assertNotIn(word, task["text"].lower())

    def test_world_after_rejects_noise(self):
        before = {"branches": ["master"], "pulls": [], "issues": [],
                  "labels": [], "milestones": [], "head": "h", "heads": {},
                  "clean": True}
        after = {"branches": ["master", "noise"], "pulls": [],
                 "issues": [], "labels": [], "milestones": [],
                 "head": "h", "heads": {}, "clean": True}
        for task in TASKS.values():
            with self.subTest(task=task["id"]):
                ok, detail = task["world_after"](before, after)
                self.assertIs(ok, False, f"{task['id']}: {detail}")


for _tid in IDS:
    setattr(HardBatch2Test, "test_positive_" + _tid, _positive(_tid))
    setattr(HardBatch2Test, "test_near_miss_" + _tid, _near_miss(_tid))
