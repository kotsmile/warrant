import { ChainInput, type ChainChip, type ChainSlot } from "@/components";
import { useState } from "react";

import { useGroupPaths, useProjects, useVocabulary } from "@/features/queries";
import {
  accessesFor,
  displayPath,
  isRoleNode,
  leafOf,
  nodeName,
  pathToSelector,
  patternString,
  scopesFor,
  selectorOf,
  selectorToPath,
  type Access,
  type AccessPattern,
  type Scope,
  type System,
} from "@/shared/lib/access";

/**
 * Building an access, as the chain it is: the system, what it reaches, which
 * one of those, and how much.
 *
 * It is `ChainInput` from the shared library and not a picker of its own, which
 * is what that component was written for — "subject picking and access picking
 * are two state machines over one component". So this file is the state
 * machine and nothing else: which slot comes next, what may fill it, and what
 * each pick means. The drawing, the keyboard and the suggestion list are the
 * library's.
 *
 * The dependency between the slots is the point. `project` and `app` are
 * ArgoCD's objects and nobody else's, ArgoCD has no groups, `org` has neither
 * and takes none of the five levels — a form of four independent dropdowns lets
 * somebody assemble `wiki:app.web-api:manage` or `org:group.ops:write`,
 * which parse in a browser and are refused by the server. A chain cannot
 * express them: each slot offers only what the ones before it allow.
 *
 * `optional` is what the Accesses page needs and the request page must not
 * have. On search the chain may be left half-made and narrows progressively
 * (`wiki:*:*` → `wiki:group.web:*`); on a request the access has to be
 * exactly one string.
 */
export function AccessPicker({
  value,
  onChange,
  optional = false,
}: {
  value: AccessPattern;
  onChange: (value: AccessPattern) => void;
  optional?: boolean;
}) {
  const [query, setQuery] = useState("");
  const paths = useGroupPaths();
  const projects = useProjects();
  // What the realm declares, from the server — the system slot lists it, and
  // the scope and access slots are its per-system answer. Empty while it loads:
  // the picker offers nothing rather than a compiled guess.
  const vocabulary = useVocabulary();
  const scopes = scopesFor(value.system, vocabulary);

  // Each chip carries what REMOVING it leaves behind, because the chips are
  // conditional — a bare `group` selector draws no object chip, an
  // `argocd:project.x` one does — so the index ChainInput reports means
  // nothing on its own. Pairing the two here is what stops "drop the level"
  // from being read as "drop the project" on one shape and not the other.
  //
  // Removing an INNER chip keeps the level: swapping the group of a finished
  // chain must not cost re-picking `read`. What the level cannot survive is a
  // change that makes it illegal — the URL round trip (patternFromParams)
  // re-checks it against accessesFor and drops it there, in the one place that
  // rule already lives.
  const steps: { chip: ChainChip; back: AccessPattern }[] = [];
  if (value.system) {
    steps.push({
      chip: { label: "System", text: value.system, value: value.system },
      back: { object: "" },
    });
  }
  if (value.scope) {
    steps.push({
      chip: {
        label: "Scope",
        text: scopes.find((s) => s.id === value.scope)?.label ?? value.scope,
        value: value.scope,
      },
      back: { system: value.system, object: "", level: value.level },
    });
  }
  if (hasObject(value) && value.objectPicked) {
    // A group chip shows the bare NAME, the way the subject field draws one —
    // names are unique across the tree, and the suggestion list is where the
    // path said which place that name is. Unresolved is a selector naming no
    // group — a link whose group was renamed away must say so rather than
    // look picked, and the selector's own words are all that is left to show.
    const path = value.scope === "group" ? selectorToPath(selectorOf(value) ?? "", paths) : undefined;
    steps.push({
      chip: {
        label: OBJECT_LABEL[value.scope as ObjectScope],
        // An unpicked object is the empty STRING, and the root group's chip
        // must read as something rather than as a blank token.
        text: value.object === "" ? "every group" : path ? nodeName(leafOf(path)) : value.object,
        value: value.object,
        unresolved: value.scope === "group" && Boolean(value.object) && !path,
      },
      back: { system: value.system, scope: value.scope, object: "", level: value.level },
    });
  }
  if (value.level) {
    steps.push({
      chip: { label: "Access", text: value.level, value: value.level },
      back: { ...value, level: undefined },
    });
  }

  const chips = steps.map((s) => s.chip);
  const slot = nextSlot();

  return (
    <div className="flex flex-col gap-1">
      <div className="flex items-center gap-2">
        <div className="flex-1">
          <ChainInput
            chips={chips}
            slot={slot}
            query={query}
            onQueryChange={setQuery}
            onPick={(item) => {
              setQuery("");
              onChange(item.apply(value));
            }}
            onRemoveFrom={(index) => {
              setQuery("");
              onChange(steps[index]?.back ?? { object: "" });
            }}
          />
        </div>
        <span className="shrink-0 rounded-lg bg-elevated px-2 py-1 font-mono text-row text-foreground">
          {patternString(value)}
        </span>
      </div>
    </div>
  );

  /**
   * The slot being filled, or undefined when the chain is complete. Returning
   * undefined is what closes the field — on a search that happens as soon as a
   * level is picked, and on a request it never happens early, because every
   * slot before the level is required.
   */
  function nextSlot(): ChainSlot<Choice> | undefined {
    if (!value.system) {
      return listSlot("System", "which system", vocabulary.map((v) => systemChoice(v.system)));
    }
    if (!value.scope) {
      return listSlot(
        "Scope",
        "what it reaches",
        scopes.map((s) => choice(s.label, s.hint, (p) => ({ ...p, scope: s.id, object: "" }))),
      );
    }
    if (value.scope === "group" && !value.objectPicked) {
      // GROUPS only, and this is the whole group slot — there is no role step
      // after it. An access reaches a GROUP; an `role-` node is a bundle that
      // HOLDS accesses, so `wiki:group.web.developer:read` is a shape the
      // realm has never carried and nothing enforces. The grammar's bare
      // `group` (the whole tree) is deliberately not offered either, and
      // neither is the root path that would spell it: no realm role is scoped
      // to the root, so a pick building one could only find nothing.
      return listSlot(
        "Group",
        "which group",
        paths
          .filter((path) => !isRoleNode(leafOf(path)) && pathToSelector(path, paths) !== "group")
          .map((path) => nodeChoice(path)),
      );
    }
    if (value.scope === "project" && !value.objectPicked) {
      // The DECLARED projects: warrant cannot create an AppProject, so a role
      // against one that is not here is refused when it is requested.
      return listSlot(
        "Project",
        "which project",
        projects.map((p) =>
          choice(p.name, p.owner ? `owned by ${p.owner}` : "no owning group declared", (v) => ({
            ...v,
            object: p.name,
            objectPicked: true,
          })),
        ),
      );
    }
    if (value.scope === "app" && !value.objectPicked) {
      // Free text: warrant reads the declared projects out of the checkout and
      // has no list of ArgoCD applications to offer.
      const typed = query.trim();
      return listSlot(
        "Application",
        "type its name",
        typed ? [choice(typed, "use this name", (p) => ({ ...p, object: typed, objectPicked: true }))] : [],
        "type the application's name",
      );
    }
    if (!value.level) {
      // On the Accesses page an unfilled slot MEANS "any", so the ghost label
      // says so — the same empty field is a narrowed search there and an
      // unfinished request here, and only the wording can tell them apart.
      //
      // What it offers is a question about the system and the scope, not a
      // constant: org has no level to open anything with, and its two account
      // actions exist system-wide only.
      return listSlot(
        "Access",
        optional ? "any access" : "how much",
        accessesFor(value.system, value.scope, vocabulary).map((a) =>
          choice(a, ACCESS_HINT[a], (p) => ({ ...p, level: a })),
        ),
      );
    }
    return undefined;
  }

  /**
   * A node offered as a pick: the choice reads as the NAME — the word a person
   * knows it by, and what the chip will say — with the path as the hint saying
   * which place in the tree that is. Picking it writes the selector's
   * qualifier: the shortest suffix of names that can only mean this node,
   * which is the spelling the server resolves.
   */
  function nodeChoice(path: string): Choice {
    const selector = pathToSelector(path, paths);
    return choice(nodeName(leafOf(path)), displayPath(path), (p) => ({
      ...p,
      object: qualifierOf(selector),
      objectPicked: true,
    }));
  }

  /**
   * A slot over a fixed list. Everything here is a set warrant already holds —
   * the systems, the scopes, the tree, the declared projects — so the fetch is
   * a filter and never a request: a chain that made a round trip to offer four
   * words would feel broken on a slow connection.
   */
  function listSlot(
    label: string,
    placeholder: string,
    items: Choice[],
    emptyHint?: string,
  ): ChainSlot<Choice> {
    return {
      label,
      placeholder,
      minLength: 0,
      emptyHint,
      itemKey: (item) => item.text,
      renderItem: (item) => (
        <span className="flex items-baseline gap-2">
          <span className="font-mono">{item.text}</span>
          {item.hint && <span className="truncate text-caption text-muted-foreground">{item.hint}</span>}
        </span>
      ),
      fetchItems: async (q) => {
        const needle = q.trim().toLowerCase();
        if (!needle) return items;
        return items.filter((i) => `${i.text} ${i.hint ?? ""}`.toLowerCase().includes(needle));
      },
    };
  }
}

/** One offered pick: what it reads as, and what choosing it does to the pattern. */
interface Choice {
  text: string;
  hint?: string;
  apply: (pattern: AccessPattern) => AccessPattern;
}

const choice = (
  text: string,
  hint: string | undefined,
  apply: (p: AccessPattern) => AccessPattern,
): Choice => ({ text, hint, apply });

const SYSTEM_HINT: Partial<Record<System, string>> = {
  org: "the organization itself — approval and the accounts",
};

const systemChoice = (system: System): Choice =>
  choice(system, SYSTEM_HINT[system], () => ({ system, object: "" }));

/**
 * What each access opens, in the words somebody picking one needs.
 *
 * The two that surprise people are spelled out rather than summarised. `write`
 * is not "read and write": the levels are disjoint, so somebody who has to see
 * what they are changing needs `read` as a second grant. And `admin` opens
 * nothing at all in the application it names — it is warrant's word for who
 * decides, which is why "make me an admin so I can use it" is the request this
 * hint exists to stop.
 */
const ACCESS_HINT: Record<Access, string> = {
  guest: "see that it exists and what shape it is, never its contents",
  read: "read what is in scope",
  write: "change and run — does NOT include read, grant read alongside",
  manage: "operate the application itself: everything in it, and its own settings",
  admin: "approve grants in this scope — opens nothing in the app itself",
  "user.create": "create an account: the person, their address, the root group",
  "user.delete": "disable an account — it is kept, not removed",
};

/** The scopes that name an object of their own, and what to call it. */
type ObjectScope = "group" | "project" | "app";

const OBJECT_LABEL: Record<ObjectScope, string> = {
  group: "Group",
  project: "Project",
  app: "Application",
};

const hasObject = (p: AccessPattern): boolean =>
  p.scope === "group" || p.scope === "project" || p.scope === "app";

/** The dotted qualifier of a group selector — empty for the bare `group`. */
const qualifierOf = (selector: string): string =>
  selector === "group" ? "" : selector.slice("group.".length);

export type { Scope };
