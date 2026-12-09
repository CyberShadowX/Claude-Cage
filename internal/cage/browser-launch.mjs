import { accessSync, closeSync, constants, fstatSync, openSync, readSync, realpathSync, statSync } from "node:fs";
import { isAbsolute } from "node:path";

export const defaultBrowserExecutable = "/usr/bin/chromium";
const overrideFile = "/etc/workbench/browser-executable";
const maxPathBytes = 4096;

export function resolveBrowserExecutable({ file = overrideFile, owner = 0, warn = console.warn } = {}) {
  let fd;
  try {
    // The guest administrator controls the override. Reject special files and
    // links before reading so a malformed configuration cannot hang startup.
    fd = openSync(file, constants.O_RDONLY | constants.O_NOFOLLOW | constants.O_NONBLOCK);
    const info = fstatSync(fd);
    if (!info.isFile() || info.uid !== owner || (info.mode & 0o022) !== 0) {
      throw new Error("untrusted browser executable configuration");
    }
    const bytes = Buffer.alloc(maxPathBytes + 1);
    const length = readSync(fd, bytes, 0, bytes.length, 0);
    if (length > maxPathBytes) throw new Error("browser executable path is too long");
    const path = new TextDecoder("utf-8", { fatal: true }).decode(bytes.subarray(0, length)).trim();
    if (!isAbsolute(path) || /[\x00-\x1f\x7f]/.test(path)) {
      throw new Error("browser executable must be a single absolute path");
    }
    const executable = realpathSync(path);
    if (!statSync(executable).isFile()) throw new Error("browser executable is not a file");
    accessSync(executable, constants.X_OK);
    return executable;
  } catch (error) {
    if (fd !== undefined || error.code !== "ENOENT") {
      warn("Configured browser executable is unavailable. Using the installed Chromium.");
    }
    return defaultBrowserExecutable;
  } finally {
    if (fd !== undefined) closeSync(fd);
  }
}

export function browserProcessEnvironment(environ = process.env) {
  const environment = { ...environ };
  delete environment.CAGE_BROWSER_BINARY;
  return environment;
}
