import { appendFileSync } from "node:fs";
import { execFileSync } from "node:child_process";
import { pathToFileURL } from "node:url";

const STRICT_SEMVER_RE = /^v?(\d+)\.(\d+)\.(\d+)$/;
const BUMP_RANK = { patch: 0, minor: 1, major: 2 };

export function parseSemver(version) {
  const match = STRICT_SEMVER_RE.exec(String(version || "").trim());
  return match ? [Number(match[1]), Number(match[2]), Number(match[3])] : null;
}

export function fmtSemver([major, minor, patch]) {
  return `${major}.${minor}.${patch}`;
}

export function bumpSemver([major, minor, patch], kind) {
  if (kind === "major") return [major + 1, 0, 0];
  if (kind === "minor") return [major, minor + 1, 0];
  return [major, minor, patch + 1];
}

export function isReleasePath(file) {
  return (
    file.endsWith(".go") ||
    file === "go.mod" ||
    file === "go.sum" ||
    file === "mise.toml" ||
    file === ".github/workflows/release.yml" ||
    file.startsWith(".github/scripts/")
  );
}

export function hasSkipRelease(subject) {
  return /\[skip release\]/i.test(String(subject || ""));
}

export function detectBumpFromMessage(message) {
  const text = String(message || "");
  if (/\[major\]/i.test(text)) return "major";
  if (/\[minor\]/i.test(text)) return "minor";
  return "patch";
}

function pickHigherBump(current, next) {
  return (BUMP_RANK[next] ?? 0) > (BUMP_RANK[current] ?? 0) ? next : current;
}

function git(args, cwd) {
  return execFileSync("git", args, {
    cwd,
    encoding: "utf8",
    stdio: ["ignore", "pipe", "pipe"],
  }).trim();
}

function gitOk(args, cwd) {
  try {
    execFileSync("git", args, { cwd, stdio: "ignore" });
    return true;
  } catch {
    return false;
  }
}

function listSemverTags(cwd, mergedRef) {
  const args = ["tag", "--list", "v*"];
  if (mergedRef) args.push("--merged", mergedRef);
  const out = git(args, cwd);
  if (!out) return [];
  const tags = [];
  for (const line of out.split(/\r?\n/)) {
    const tag = line.trim();
    const semver = parseSemver(tag);
    if (semver && tag === `v${fmtSemver(semver)}`) tags.push({ tag, semver });
  }
  tags.sort((a, b) => {
    for (let i = 0; i < 3; i++) {
      if (a.semver[i] !== b.semver[i]) return b.semver[i] - a.semver[i];
    }
    return 0;
  });
  return tags;
}

function changedFiles(hash, cwd) {
  const hasParent = gitOk(["rev-parse", "--verify", `${hash}^1`], cwd);
  const out = hasParent
    ? git(["diff", "--name-only", `${hash}^1`, hash], cwd)
    : git(["diff-tree", "--no-commit-id", "--name-only", "-r", "--root", hash], cwd);
  return out ? out.split(/\r?\n/).map((line) => line.trim()).filter(Boolean) : [];
}

function commitsSince(cwd, baseTag, targetSha, firstParent) {
  const range = baseTag ? `${baseTag}..${targetSha}` : targetSha;
  const args = ["log"];
  if (firstParent) args.push("--first-parent");
  args.push("--format=%H%x1f%s%x1f%B%x1e", range);
  const raw = git(args, cwd);
  if (!raw) return [];
  return raw
    .split("\x1e")
    .map((entry) => entry.replace(/^\n+/, ""))
    .filter(Boolean)
    .map((entry) => {
      const [hash = "", subject = "", body = ""] = entry.split("\x1f");
      return { hash: hash.trim(), subject: subject.trim(), body };
    });
}

function githubReleaseExists(tag) {
  if (process.env.CHECK_GITHUB_RELEASE !== "1") return true;
  try {
    execFileSync("gh", ["release", "view", tag], { stdio: "ignore" });
    return true;
  } catch {
    return false;
  }
}

export function resolveReleasePlan({
  cwd = process.cwd(),
  eventName = process.env.GITHUB_EVENT_NAME || "push",
  refType = process.env.GITHUB_REF_TYPE || "",
  ref = process.env.GITHUB_REF || "",
  refName = process.env.GITHUB_REF_NAME || "",
  targetSha = process.env.TARGET_SHA || "",
  inputBump = process.env.INPUT_BUMP || "patch",
  inputVersion = process.env.INPUT_VERSION || "",
} = {}) {
  const sha = targetSha ? git(["rev-parse", targetSha], cwd) : git(["rev-parse", "HEAD"], cwd);
  const highestTag = listSemverTags(cwd)[0] || null;
  const baseTag = listSemverTags(cwd, sha)[0] || null;

  const isTagPush =
    eventName === "push" &&
    (refType === "tag" || ref.startsWith("refs/tags/") || (!refType && !ref && refName.startsWith("v")));
  if (isTagPush) {
    const version = String(refName || "").trim().replace(/^v/, "");
    if (!parseSemver(version)) throw new Error(`Invalid release tag: ${refName} (expected vX.Y.Z)`);
    return {
      skip: false,
      version,
      tag: `v${version}`,
      createTag: false,
      sha,
      bump: "manual-tag",
      reason: `manual tag push v${version}`,
    };
  }

  if (eventName === "workflow_dispatch") {
    let bump = inputBump || "patch";
    let version = String(inputVersion || "").trim().replace(/^v/, "");
    if (version) {
      if (!parseSemver(version)) throw new Error(`Invalid explicit version: ${inputVersion}`);
      if (gitOk(["rev-parse", "--verify", `refs/tags/v${version}`], cwd)) {
        throw new Error(`Tag v${version} already exists`);
      }
      bump = "explicit";
    } else {
      if (!["patch", "minor", "major"].includes(bump)) throw new Error(`Invalid bump input: ${bump}`);
      version = fmtSemver(bumpSemver(highestTag ? highestTag.semver : [0, 0, 0], bump));
    }
    return {
      skip: false,
      version,
      tag: `v${version}`,
      createTag: true,
      sha,
      bump,
      reason: `manual workflow_dispatch (${bump})`,
    };
  }

  const headSubject = git(["log", "-1", "--format=%s", sha], cwd);
  if (hasSkipRelease(headSubject)) {
    return {
      skip: true,
      version: "",
      tag: "",
      createTag: false,
      sha,
      bump: "patch",
      reason: "HEAD commit subject contains [skip release]",
    };
  }

  const headTags = git(["tag", "--points-at", sha], cwd)
    .split(/\r?\n/)
    .map((tag) => tag.trim())
    .filter((tag) => parseSemver(tag));
  if (headTags.length > 0) {
    const tag = headTags.sort((a, b) => {
      const left = parseSemver(a);
      const right = parseSemver(b);
      for (let i = 0; i < 3; i++) if (left[i] !== right[i]) return right[i] - left[i];
      return 0;
    })[0];
    if (githubReleaseExists(tag)) {
      return {
        skip: true,
        version: tag.replace(/^v/, ""),
        tag,
        createTag: false,
        sha,
        bump: "patch",
        reason: `HEAD is already tagged as ${tag}`,
      };
    }
    return {
      skip: false,
      version: tag.replace(/^v/, ""),
      tag,
      createTag: false,
      sha,
      bump: "retry",
      reason: `${tag} exists but GitHub Release is missing`,
    };
  }

  if (highestTag && gitOk(["merge-base", "--is-ancestor", sha, highestTag.tag], cwd)) {
    return {
      skip: true,
      version: "",
      tag: "",
      createTag: false,
      sha,
      bump: "patch",
      reason: `commit ${sha.slice(0, 7)} is already an ancestor of ${highestTag.tag}`,
    };
  }

  const commits = commitsSince(cwd, baseTag?.tag || null, sha, true);
  if (commits.length === 0) {
    return {
      skip: true,
      version: "",
      tag: "",
      createTag: false,
      sha,
      bump: "patch",
      reason: `no new commits since ${baseTag?.tag || "initial commit"}`,
    };
  }

  const files = new Set();
  for (const commit of commits) {
    if (hasSkipRelease(commit.subject)) continue;
    for (const file of changedFiles(commit.hash, cwd)) files.add(file);
  }

  let bump = "patch";
  for (const commit of commitsSince(cwd, baseTag?.tag || null, sha, false)) {
    if (hasSkipRelease(commit.subject)) continue;
    bump = pickHigherBump(bump, detectBumpFromMessage(`${commit.subject}\n${commit.body}`));
  }

  const matched = [...files].filter(isReleasePath);
  if (matched.length === 0) {
    return {
      skip: true,
      version: "",
      tag: "",
      createTag: false,
      sha,
      bump,
      reason: `no release-affecting files changed since ${baseTag?.tag || "initial commit"}`,
    };
  }

  const version = fmtSemver(bumpSemver(highestTag ? highestTag.semver : [0, 0, 0], bump));
  return {
    skip: false,
    version,
    tag: `v${version}`,
    createTag: true,
    sha,
    bump,
    reason: `matched ${matched.slice(0, 5).join(", ")} since ${baseTag?.tag || "root"} (bump=${bump})`,
  };
}

function writeGitHubOutput(plan) {
  if (!process.env.GITHUB_OUTPUT) return;
  appendFileSync(
    process.env.GITHUB_OUTPUT,
    [
      `skip=${plan.skip}`,
      `version=${plan.version}`,
      `tag=${plan.tag}`,
      `create_tag=${plan.createTag}`,
      `sha=${plan.sha}`,
      `bump=${plan.bump}`,
    ].join("\n") + "\n",
  );
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  const plan = resolveReleasePlan();
  console.log(plan.skip ? `Skipping release: ${plan.reason}` : `Planned release ${plan.tag} at ${plan.sha.slice(0, 7)}: ${plan.reason}`);
  writeGitHubOutput(plan);
}
