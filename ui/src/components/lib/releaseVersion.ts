/**
 * Turns a deployed image tag ("6.e1f82dd0db" — or the retired "6-e1f82dd0db"
 * and "e1f82dd0db.release-6" forms) into a short "v6" label; unknown or empty
 * tags read as "dev".
 *
 * Every devtool is deployed the same way — CI tags `<project>/release-N`, the
 * image carries that number and the commit — so every devtool has the same
 * footer to render and the same problem with rendering it raw: a ten-character
 * commit hash in the corner of a sidebar is noise nobody can read and nobody
 * needs, while the release number is the thing people actually say out loud.
 *
 * Show this; put the full tag in a `title` so the hash is one hover away.
 */
export function releaseVersion(tag: string): string {
  if (!tag) return "dev";
  const m = tag.match(/^(\d+)[.-][0-9a-f]+$/) ?? tag.match(/release-(\d+)/);
  return m ? `v${m[1]}` : tag;
}
