import { createHash } from "node:crypto";
import { readFile } from "node:fs/promises";
import { join } from "node:path";

// Monaco 0.58.0 plus patches/monaco-editor@0.58.0.patch. Both shipped AMD
// code and the ESM source contain the official DOMPurify 3.5.1 implementation.
// Fail closed if a reinstall loses the patch or an upgrade changes either file.
export async function verifyMonacoSanitizer(source) {
  const files = {
    "min/vs/editor-CG9c2pE-.js": "3cbb50808dcb046bff45491ed9bbf8198489b4caf022df38b6832a772a2787b7",
    "esm/vs/base/browser/dompurify/dompurify.js": "28fc777156fb3fcd565e6cd6521743b8928191517ea795c8a86913bfd1c8b8d7",
  };
  for (const [file, expected] of Object.entries(files)) {
    const actual = createHash("sha256").update(await readFile(join(source, file))).digest("hex");
    if (actual !== expected) throw new Error(`Monaco sanitizer patch missing or changed: ${file}`);
  }
}
