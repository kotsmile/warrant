import { useId } from "react";

import { Frame, type TileProps } from "./tile";

// The warrant: a person, head and shoulders. A tool about who may pass is drawn
// as the one who decides it, not as a key or a shield — both of which read as
// "secret" rather than "permission".
//
// Two shapes and a GAP between them, which is the whole legibility budget: with
// no hat brim to give the mark its width, the shoulders are what spans it (40
// of 64, wider than the brim was) and the 5px of gradient between them and the
// head is what stops the pair fusing into one blob at tab size. The shoulders
// sit at lower opacity so the head still reads first.
export function WarrantMark(props: TileProps) {
  const id = useId();
  return (
    <Frame {...props} id={id} from="#FB7185" via="#E11D48" to="#881337">
      <circle cx="32" cy="23.5" r="9.5" fill="#fff" fillOpacity="0.95" />
      <path d="M12 54 v-3 a20 13 0 0 1 40 0 v3 Z" fill="#fff" fillOpacity="0.82" />
    </Frame>
  );
}

// Two tapes of teeth converging into a slider and leaving as one closed seam:
// two services in, one workflow, one thing happening. Taller than wide, so it
// is fitted on HEIGHT (44 of 64).
