"""Require the successful main push CI for exactly the tree being released."""
import json
import os
import subprocess
import sys
import time

REPO = "apv022/sol"
WORKFLOW = ".github/workflows/ci.yml"
REQUIRED = {
    "test (ubuntu-latest)": {"gofmt", "vet", "test", "build"},
    "test (macos-latest)": {"vet", "test", "build"},
    "windows": {"vet and test the launcher", "build Sol.exe", "end to end in WSL2"},
    "vuln": {"govulncheck"},
}


def api(path):
    return json.loads(subprocess.check_output(
        ["gh", "api", f"repos/{REPO}/{path}"], timeout=45))


def require(ok, reason):
    if not ok:
        raise RuntimeError(reason)


def evidence(sha, get=api):
    require(get("git/ref/heads/main")["object"]["sha"] == sha, "main moved")
    workflow = get("actions/workflows/ci.yml")
    require(workflow["path"] == WORKFLOW and workflow["state"] == "active",
            "expected active ci.yml")
    # Use the workflow ID, never a display name or a commit status. Do not
    # filter by success: a newer pending or failed run supersedes old results.
    runs = get(f"actions/workflows/{workflow['id']}/runs?event=push&branch=main"
               f"&head_sha={sha}&per_page=100")
    require(runs["total_count"] == len(runs["workflow_runs"]), "ambiguous run list")
    if not runs["total_count"]:
        return None
    run = max(runs["workflow_runs"], key=lambda r: r["id"])
    require(run["head_sha"] == sha and run["event"] == "push"
            and run["head_branch"] == "main" and run["path"] == WORKFLOW
            and run["workflow_id"] == workflow["id"]
            and run["repository"]["full_name"] == REPO
            and run["head_repository"]["full_name"] == REPO, "unexpected CI source")
    if run["status"] != "completed":
        return None
    require(run["conclusion"] == "success", "CI did not succeed")
    rid, attempt = run["id"], run["run_attempt"]
    data = get(f"actions/runs/{rid}/attempts/{attempt}/jobs?per_page=100")
    jobs = data["jobs"]
    require(data["total_count"] == len(jobs) == len(REQUIRED)
            and {j["name"] for j in jobs} == REQUIRED.keys(), "incomplete CI matrix")
    for job in jobs:
        require(job["run_id"] == rid and job["run_attempt"] == attempt
                and job["head_sha"] == sha and job["status"] == "completed"
                and job["conclusion"] == "success", "unsuccessful CI job")
        successful = {s["name"] for s in job["steps"] if s["conclusion"] == "success"}
        require(REQUIRED[job["name"]] <= successful, "required CI step did not pass")
    return f"{sha}:{rid}:{attempt}"


def main():
    sha = os.environ["GITHUB_SHA"]
    require(os.environ["GITHUB_REPOSITORY"] == REPO
            and os.environ["GITHUB_REF"] == "refs/heads/main"
            and subprocess.check_output(["git", "rev-parse", "HEAD"], text=True).strip() == sha,
            "unexpected checkout")
    if sys.argv[1:] == ["verify"]:
        require(evidence(sha) == os.environ["PLATFORM_PROOF"], "CI attempt changed")
        return
    require(sys.argv[1:] == ["wait"], "expected wait or verify")
    deadline = time.monotonic() + 45 * 60
    while time.monotonic() < deadline:
        proof = evidence(sha)
        if proof:
            print("proof=" + proof)
            return
        time.sleep(30)
    raise RuntimeError("no completed main push CI for this SHA")


if __name__ == "__main__":
    main()
