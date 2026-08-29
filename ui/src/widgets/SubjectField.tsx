import { SubjectPicker, SuggestInput } from "@/components";

import { useGroupPaths } from "@/features/queries";
import { api } from "@/shared/api/client";
import { pathToSelector } from "@/shared/lib/access";

/**
 * One row of the group dropdown, for the selector field below.
 */
interface SubjectOption {
  kind: "user" | "group";
  value: string;
  hint?: string;
}

/**
 * Who a request is about: a person, a group, or a role inside a group — one
 * chip, one chip, two chips, from `GET /api/directory` (the same oidcx
 * directory wiki's delegation field asks). The grammar lives in
 * `SubjectPicker`; both consoles get it from there.
 *
 * The value is the CANONICAL one — a nickname or the node's full path — which
 * is what a request carries and what a link to this form carries. Free text
 * stays legal until something is picked: the directory makes the typo
 * unlikely, the server is what decides.
 */
export function SubjectField({
  value,
  onChange,
  users = true,
  groups = true,
  placeholder,
}: {
  value: string;
  onChange: (value: string) => void;
  users?: boolean;
  groups?: boolean;
  placeholder: string;
}) {
  return (
    <SubjectPicker
      value={value}
      onChange={onChange}
      directory={api.directory}
      users={users}
      groups={groups}
      placeholder={placeholder}
      inputClassName="text-sm"
    />
  );
}

/**
 * The tail of a `group.…` selector: picking `/acme/ops/devtools` writes
 * `devtools`, and picking `/acme/web/developer` writes `web.developer`
 * — the shortest suffix that can only mean that group, computed against the
 * tree (see pathToSelector).
 *
 * The suggestion's identity is its full PATH, never its leaf: two groups may
 * end in `developer`, and a list keyed on the leaf would drop one of them.
 * Empty is legal and means the tree root — every group.
 */
export function GroupSelectorField({
  value,
  onChange,
}: {
  value: string;
  onChange: (value: string) => void;
}) {
  const paths = useGroupPaths();

  const fetchGroups = async (q: string, signal: AbortSignal): Promise<SubjectOption[]> => {
    const d = await api.directory(q, signal);
    return d.groups.map((group) => ({
      kind: "group" as const,
      value: pathToSelector(group.path, paths).replace(/^group\.?/, ""),
      hint: group.path,
    }));
  };

  return (
    <SuggestInput
      value={value}
      onChange={onChange}
      fetchItems={fetchGroups}
      itemKey={(s) => s.hint ?? s.value}
      itemValue={(s) => s.value}
      placeholder="devtools"
      minLength={0}
      inputClassName="text-sm"
      renderItem={(s) => (
        <span className="flex items-baseline gap-2">
          <span className="font-mono">{s.hint}</span>
          <span className="truncate text-caption text-muted-foreground">
            group{s.value ? `.${s.value}` : ""}
          </span>
        </span>
      )}
    />
  );
}
