// Preserve the reviewed build/runtime dependency boundary after the advisory
// withdrawal: Parcel's build/dev watcher must stay outside standalone runtime.
import { readdirSync, readFileSync } from 'node:fs';
import { join } from 'node:path';

const root = '.next';
const traces = readdirSync(root, { recursive: true })
  .filter(path => path.endsWith('.nft.json') && !path.startsWith('standalone/'));
if (!traces.length) throw new Error('No Next build traces found');
for (const trace of traces) {
  const { files } = JSON.parse(readFileSync(join(root, trace), 'utf8'));
  for (const file of files) {
    // Next's separately bundled compiled/picomatch is not this npm chain.
    if (/node_modules\/(?:@parcel\/watcher|picomatch)\//.test(file.replaceAll('\\', '/'))) {
      throw new Error(`Unexpected build-only runtime dependency: ${trace} ships ${file}`);
    }
  }
}
const { config } = JSON.parse(readFileSync(join(root, 'required-server-files.json'), 'utf8'));
if (config.images?.unoptimized !== true || config.images.remotePatterns?.length) {
  throw new Error('Review the runtime dependency boundary before enabling image pattern consumers');
}
console.log(`Runtime dependency boundary verified across ${traces.length} build traces`);
