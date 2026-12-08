import { createRequire } from "node:module";
import { readFileSync, realpathSync } from "node:fs";
import { dirname, join } from "node:path";
import { runInNewContext } from "node:vm";
import { describe, expect, it } from "vitest";

const monaco = join(__dirname, "../node_modules/monaco-editor");
const fromMonaco = createRequire(realpathSync(join(monaco, "package.json")));
const upstream = dirname(fromMonaco.resolve("dompurify"));
const chunk = readFileSync(join(monaco, "min/vs/editor-CG9c2pE-.js"), "utf8");
const start = chunk.indexOf("function P9(s=Mre()){");
const end = chunk.indexOf("return module.exports(s);}", start) + "return module.exports(s);}".length;
const factory = chunk.slice(start, end);

describe("Monaco's shipped sanitizer patch", () => {
  it("embeds the complete official 3.5.1 sanitizer, rather than changing a version label", () => {
    const min = readFileSync(join(upstream, "purify.min.js"), "utf8").replace(/\/\/# sourceMappingURL=.*$/m, "");
    expect(start).toBeGreaterThan(0);
    expect(factory).toBe(`function P9(s=Mre()){const module={exports:{}};const exports=module.exports;\n${min}\nreturn module.exports(s);}`);
    expect(readFileSync(join(monaco, "esm/vs/base/browser/dompurify/dompurify.js"), "utf8"))
      .toBe(readFileSync(join(upstream, "purify.es.mjs"), "utf8"));
  });

  it("prevents template expression reassembly after parsing sanitized nested forms", () => {
      const sanitizer = runInNewContext(`${factory}; P9(window)`, { window });
      expect(sanitizer.version).toBe("3.5.1");
      const clean = sanitizer.sanitize("<form><div>{</form><form>{constructor.constructor('alert(1)')()}</form>}", { SAFE_FOR_TEMPLATES: true });
      const host = window.document.createElement("div");
      host.innerHTML = clean;
      expect(host.textContent).not.toContain("{{");
      expect(sanitizer.sanitize('<b>safe</b><img src=x onerror="alert(1)"><script>alert(1)</script>')).toBe('<b>safe</b><img src="x">');
  });
});
