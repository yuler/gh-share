import test from "node:test";
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { mkdtempSync, mkdirSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { resolveReleasePlan } from "./resolve-release.mjs";

function createRepo() {
  const dir = mkdtempSync(join(tmpdir(), "gh-share-release-"));
  const run = (...args) =>
    execFileSync("git", args, {
      cwd: dir,
      encoding: "utf8",
      env: {
        ...process.env,
        GIT_AUTHOR_NAME: "Test",
        GIT_AUTHOR_EMAIL: "test@example.com",
        GIT_COMMITTER_NAME: "Test",
        GIT_COMMITTER_EMAIL: "test@example.com",
      },
    }).trim();

  const commitFile = (relPath, content, message) => {
    const full = join(dir, relPath);
    mkdirSync(dirname(full), { recursive: true });
    writeFileSync(full, content);
    run("add", relPath);
    run("commit", "-m", message);
    return run("rev-parse", "HEAD");
  };

  run("init", "-b", "main");
  return {
    dir,
    run,
    commitFile,
    cleanup: () => rmSync(dir, { recursive: true, force: true }),
  };
}

test("first release is v0.0.1 when no tag exists", () => {
  const repo = createRepo();
  try {
    repo.commitFile("main.go", "package main\n", "🎉 Bootstrap");
    const plan = resolveReleasePlan({ cwd: repo.dir, eventName: "push", refType: "branch", refName: "main" });
    assert.equal(plan.skip, false);
    assert.equal(plan.version, "0.0.1");
    assert.equal(plan.tag, "v0.0.1");
    assert.equal(plan.bump, "patch");
    assert.equal(plan.createTag, true);
  } finally {
    repo.cleanup();
  }
});

test("go changes bump patch and docs-only commits are skipped", () => {
  const repo = createRepo();
  try {
    repo.commitFile("main.go", "package main\n", "init");
    repo.run("tag", "v0.0.1");
    repo.commitFile("main.go", "package main // fix\n", "🐛 [core] Fix recap window");
    const plan = resolveReleasePlan({ cwd: repo.dir, eventName: "push", refType: "branch", refName: "main" });
    assert.equal(plan.version, "0.0.2");
    assert.equal(plan.bump, "patch");

    repo.run("tag", "v0.0.2");
    repo.commitFile("README.md", "# docs\n", "📝 [docs] Update readme");
    const skipped = resolveReleasePlan({ cwd: repo.dir, eventName: "push", refType: "branch", refName: "main" });
    assert.equal(skipped.skip, true);
  } finally {
    repo.cleanup();
  }
});

test("[major] outranks [minor], and [skip release] on HEAD skips", () => {
  const repo = createRepo();
  try {
    repo.commitFile("main.go", "v1\n", "init");
    repo.run("tag", "v0.1.4");
    repo.commitFile("main.go", "v2\n", "✨ [core] Add filter [minor]");
    repo.commitFile("internal/format/format.go", "v2\n", "💥 [format] Breaking output [major]");
    const plan = resolveReleasePlan({ cwd: repo.dir, eventName: "push", refType: "branch", refName: "main" });
    assert.equal(plan.version, "1.0.0");
    assert.equal(plan.bump, "major");

    repo.commitFile("main.go", "v3\n", "🔧 [core] Chore [skip release]");
    const skipped = resolveReleasePlan({ cwd: repo.dir, eventName: "push", refType: "branch", refName: "main" });
    assert.equal(skipped.skip, true);
  } finally {
    repo.cleanup();
  }
});

test("a commit already behind the highest tag is skipped", () => {
  const repo = createRepo();
  try {
    repo.commitFile("main.go", "v1\n", "init");
    repo.run("tag", "v0.0.1");
    const older = repo.commitFile("main.go", "v2\n", "fix");
    repo.commitFile("main.go", "v3\n", "fix again");
    repo.run("tag", "v0.0.2");
    const plan = resolveReleasePlan({
      cwd: repo.dir,
      eventName: "push",
      refType: "branch",
      refName: "main",
      targetSha: older,
    });
    assert.equal(plan.skip, true);
    assert.match(plan.reason, /ancestor of v0\.0\.2/);
  } finally {
    repo.cleanup();
  }
});

test("workflow_dispatch bumps minor or uses an explicit version", () => {
  const repo = createRepo();
  try {
    repo.commitFile("main.go", "v1\n", "init");
    repo.run("tag", "v0.0.4");
    const minor = resolveReleasePlan({ cwd: repo.dir, eventName: "workflow_dispatch", inputBump: "minor" });
    assert.equal(minor.version, "0.1.0");
    assert.equal(minor.createTag, true);

    const explicit = resolveReleasePlan({
      cwd: repo.dir,
      eventName: "workflow_dispatch",
      inputVersion: "2.0.0",
    });
    assert.equal(explicit.version, "2.0.0");
    assert.equal(explicit.bump, "explicit");
  } finally {
    repo.cleanup();
  }
});

test("a pushed v* tag is reused", () => {
  const repo = createRepo();
  try {
    repo.commitFile("main.go", "v1\n", "init");
    repo.run("tag", "v0.3.0");
    const plan = resolveReleasePlan({
      cwd: repo.dir,
      eventName: "push",
      refType: "tag",
      refName: "v0.3.0",
    });
    assert.equal(plan.skip, false);
    assert.equal(plan.tag, "v0.3.0");
    assert.equal(plan.createTag, false);
  } finally {
    repo.cleanup();
  }
});
