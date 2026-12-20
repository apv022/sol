"""Synthetic API responses only. Never post a check or use signing secrets."""
import unittest
from unittest.mock import patch

import require_ci as ci


class Gate(unittest.TestCase):
    def setUp(self):
        self.sha = "a" * 40
        source = {"full_name": ci.REPO}
        self.run = dict(id=10, workflow_id=7, run_attempt=1, path=ci.WORKFLOW,
                        event="push", head_sha=self.sha, head_branch="main",
                        repository=source, head_repository=source, status="completed",
                        conclusion="success", actor={"login": "automation[bot]"})
        self.jobs = [dict(name=name, run_id=10, run_attempt=1, head_sha=self.sha,
                          status="completed", conclusion="success",
                          steps=[dict(name=s, conclusion="success") for s in steps])
                     for name, steps in ci.REQUIRED.items()]
        self.runs = [self.run]
        self.head = self.sha

    def get(self, path):
        if path == "git/ref/heads/main":
            return {"object": {"sha": self.head}}
        if path == "actions/workflows/ci.yml":
            return dict(id=7, path=ci.WORKFLOW, state="active")
        if path.startswith("actions/workflows/7/runs?"):
            self.assertIn("head_sha=" + self.sha, path)
            return dict(total_count=len(self.runs), workflow_runs=self.runs)
        self.assertEqual(path, "actions/runs/10/attempts/1/jobs?per_page=100")
        return dict(total_count=len(self.jobs), jobs=self.jobs)

    def check(self):
        return ci.evidence(self.sha, self.get)

    def test_automated_push_and_pin_change(self):
        self.assertEqual(self.check(), self.sha + ":10:1")
        self.head = "b" * 40
        with self.assertRaises(RuntimeError):
            self.check()

    def test_missing_or_newer(self):
        self.runs.clear()
        self.assertIsNone(self.check())
        newer = dict(self.run, id=11, status="queued", conclusion=None)
        self.runs.extend([newer, self.run])
        self.assertIsNone(self.check())
        newer.update(status="completed", conclusion="failure")
        with self.assertRaises(RuntimeError):
            self.check()

    def test_wrong_source(self):
        for field, value in dict(head_sha="b"*40, head_branch="validation/x",
                                 event="pull_request", path="other", workflow_id=8,
                                 head_repository={"full_name": "other/sol"},
                                 conclusion="cancelled").items():
            with self.subTest(field=field), patch.dict(self.run, {field: value}):
                with self.assertRaises(RuntimeError):
                    self.check()

    def test_jobs(self):
        for job in self.jobs:
            for field, value in dict(steps=[], run_attempt=2, conclusion="skipped",
                                     run_id=11, head_sha="b"*40).items():
                with patch.dict(job, {field: value}), self.assertRaises(RuntimeError):
                    self.check()
        self.jobs.pop()
        with self.assertRaises(RuntimeError):
            self.check()


if __name__ == "__main__":
    unittest.main()
