import assert from "node:assert/strict";
import { chmod, mkdtemp, realpath, rm, symlink, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import test from "node:test";
import { browserProcessEnvironment, defaultBrowserExecutable, resolveBrowserExecutable } from "./browser-launch.mjs";

test("browser override uses an administrator-owned file and falls back for invalid input", {
  skip: process.platform === "win32",
}, async (t) => {
  const directory = await mkdtemp(join(tmpdir(), "cage-browser-launch-"));
  t.after(() => rm(directory, { recursive: true, force: true }));
  const file = join(directory, "browser-executable");
  const executable = join(directory, "chrome");
  await writeFile(executable, "#!/bin/sh\nexit 0\n", { mode: 0o700 });
  const warnings = [];
  const options = { file, owner: process.getuid(), warn: (warning) => warnings.push(warning) };

  assert.equal(resolveBrowserExecutable(options), defaultBrowserExecutable);
  assert.equal(warnings.length, 0);
  await writeFile(file, executable + "\n", { mode: 0o600 });
  assert.equal(resolveBrowserExecutable(options), await realpath(executable));
  assert.equal(resolveBrowserExecutable({ ...options, owner: options.owner + 1 }), defaultBrowserExecutable);

  await chmod(file, 0o666);
  assert.equal(resolveBrowserExecutable(options), defaultBrowserExecutable);
  await chmod(file, 0o600);
  const linkedConfig = join(directory, "linked-config");
  await symlink(file, linkedConfig);
  assert.equal(resolveBrowserExecutable({ ...options, file: linkedConfig }), defaultBrowserExecutable);

  for (const content of ["chrome", executable + "\n" + executable, join(directory, "missing")]) {
    await writeFile(file, content);
    assert.equal(resolveBrowserExecutable(options), defaultBrowserExecutable);
  }
  await writeFile(file, executable);
  await chmod(executable, 0o600);
  assert.equal(resolveBrowserExecutable(options), defaultBrowserExecutable);
  assert.equal(warnings.length, 7);
  assert.ok(warnings.every((warning) => !warning.includes(directory)));
});

test("browser launch removes the old selector from the child environment", () => {
  const original = { CAGE_BROWSER_BINARY: "/custom/chrome", DISPLAY: ":77", LANG: "en_US.UTF-8" };
  assert.deepEqual(browserProcessEnvironment(original), { DISPLAY: ":77", LANG: "en_US.UTF-8" });
  assert.equal(original.CAGE_BROWSER_BINARY, "/custom/chrome");
});
