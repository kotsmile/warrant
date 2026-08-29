import { useState } from "react";

import { initials } from "../lib/initials";

// Avatar renders the account's picture when there is one, and author initials
// on a slate chip when there is not — the realm's `picture` attribute is
// optional, and GitLab payloads (ci's timeline) carry no avatar at all. A
// URL that fails to load falls back to initials too, so a stale link never
// renders as a broken-image glyph.
// `tile` squares it with the app tiles' corner radius (rx 14 on the 64 grid,
// see tile.tsx) for the one place it stands in their column: the dock.
export function Avatar({
  name,
  src,
  size = 28,
  tile = false,
}: {
  name: string;
  src?: string;
  size?: number;
  tile?: boolean;
}) {
  const [broken, setBroken] = useState(false);
  const radius = tile ? { borderRadius: (size * 14) / 64 } : {};

  if (src && !broken) {
    return (
      <img
        src={src}
        alt={name}
        title={name}
        onError={() => setBroken(true)}
        className={`shrink-0 object-cover ${tile ? "" : "rounded-full"}`}
        style={{ width: size, height: size, ...radius }}
      />
    );
  }

  return (
    <span
      className={`flex shrink-0 items-center justify-center bg-muted text-caption font-semibold text-muted-foreground ${
        tile ? "" : "rounded-full"
      }`}
      style={{ width: size, height: size, ...radius }}
      title={name}
    >
      {initials(name)}
    </span>
  );
}
