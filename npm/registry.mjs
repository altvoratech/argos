// Serve the actual packed manifests to npm, so it must resolve optionalDependencies
// just as it would on the public registry. No writes, credentials or upstream.
import { execFileSync } from "node:child_process";
import { createHash } from "node:crypto";
import { once } from "node:events";
import { createReadStream, readdirSync } from "node:fs";
import { createServer } from "node:http";
import { join } from "node:path";

export async function registry(dir) {
  const files = new Map();
  const manifests = new Map();
  for (const name of readdirSync(dir).filter((name) => name.endsWith(".tgz"))) {
    const file = join(dir, name);
    // A relative name: GNU tar reads the colon of a Windows drive as a remote host.
    const pkg = JSON.parse(execFileSync("tar", ["-xzOf", name, "package/package.json"], { cwd: dir }));
    const hash = createHash("sha512");
    for await (const chunk of createReadStream(file)) hash.update(chunk);
    files.set(`/${name}`, file);
    pkg.dist = { tarball: `/${name}`, integrity: `sha512-${hash.digest("base64")}` };
    manifests.set(`/${pkg.name}`, pkg);
  }
  const server = createServer((req, res) => {
    const path = req.url.replace(/%2f/gi, "/");
    const file = files.get(path);
    if (file) return createReadStream(file).pipe(res);
    const pkg = manifests.get(path);
    if (!pkg) return res.writeHead(404).end();
    res.setHeader("Content-Type", "application/json");
    res.end(JSON.stringify({ name: pkg.name, "dist-tags": { latest: pkg.version }, versions: { [pkg.version]: pkg } }));
  });
  server.listen(0, "127.0.0.1");
  await once(server, "listening");
  const url = `http://127.0.0.1:${server.address().port}`;
  for (const pkg of manifests.values()) pkg.dist.tarball = url + pkg.dist.tarball;
  return { url, close: () => server.close() };
}
