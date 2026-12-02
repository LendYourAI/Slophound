#!/bin/sh
# Task contract schema parsing, path-overlap / DAG cycle validation, and block verification ledger.
# Uses stdlib Python via lib/json.sh; never executes eval on untrusted issue or contract text.

if ! command -v json__backend_bin >/dev/null 2>&1; then
  _CONTRACT_LIB_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
  if [ -f "$_CONTRACT_LIB_DIR/json.sh" ]; then
    . "$_CONTRACT_LIB_DIR/json.sh"
  fi
fi

if ! command -v config_load >/dev/null 2>&1; then
  _CONTRACT_LIB_DIR=${_CONTRACT_LIB_DIR:-$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)}
  if [ -f "$_CONTRACT_LIB_DIR/config.sh" ]; then
    . "$_CONTRACT_LIB_DIR/config.sh"
  fi
fi

contract__require_python() {
  kind=$(json__backend_kind) || {
    printf 'slophound: Python 3 with json module is required for contract/verify commands\n' >&2
    return 2
  }
  if [ "$kind" != "python" ]; then
    printf 'slophound: Python 3 is required for contract/verify commands\n' >&2
    return 2
  fi
  json__backend_bin
}

contract__normalize_path() {
  p=${1:-}
  if [ "$p" = "-" ] || [ -z "$p" ]; then
    printf '%s\n' "$p"
    return 0
  fi
  if command -v cygpath >/dev/null 2>&1; then
    case "$p" in
      /*)
        cygpath -m -- "$p"
        return 0
        ;;
    esac
  fi
  printf '%s\n' "$p"
}

contract__schema_path() {
  root_dir=${SLOPHOUND_ROOT:-}
  if [ -z "$root_dir" ]; then
    lib_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
    root_dir=$(CDPATH= cd -- "$lib_dir/.." && pwd)
  fi
  contract__normalize_path "$root_dir/schema/task-contract.v1.json"
}

contract__write_atomic() {
  dest_file=$1
  src_file=$2
  dest_dir=$(dirname -- "$dest_file")
  mkdir -p -- "$dest_dir"
  case "$dest_dir" in
    -*) safe_dir="./$dest_dir" ;;
    *) safe_dir="$dest_dir" ;;
  esac
  tmp_dest=$(mktemp -- "$safe_dir/.slophound-tmp.XXXXXX")
  cat -- "$src_file" > "$tmp_dest"
  mv -f -- "$tmp_dest" "$dest_file"
}

contract_usage() {
  cat <<'EOF'
Usage: slophound contract <subcommand> [options]

Subcommands:
  parse <file-or-dash> [--title <title>] [--id <id>] [--out <json>]
      Parse a JSON contract or GitHub Issue Form Markdown into canonical contract JSON.
  validate [<file-or-dash>] [--title <title>] [--id <id>] [--dag <dir-or-json>] [--repo-dir <dir>] [--protected <glob>]...
      Validate contract schema, path traversal/overlaps, and dependency DAG cycles.
EOF
}

verify_usage() {
  cat <<'EOF'
Usage: slophound verify <subcommand> [options]

Subcommands:
  init [--ledger <file>] [--contract <file>] [--title <title>]
      Initialize a block verification ledger (default .slophound-ledger.json).
  record [--ledger <file>] --block <name> --state <text> --preconditions <text> --postconditions <text> --invariants <csv-or-repeated> --failure-modes <text> --test <test-name> [--transitions <text>]
      Record a verified block specification and map its invariants to passing test names.
  check [--ledger <file>] [--contract <file>] [--title <title>]
      Verify all recorded block and contract invariants map to at least one passing test.
EOF
}

contract__run_python() {
  py_bin=$(contract__require_python) || return $?
  schema_file=$(contract__schema_path)
  if [ ! -f "$schema_file" ]; then
    printf 'slophound contract: missing schema file %s\n' "$schema_file" >&2
    return 2
  fi
  SLOPHOUND_SCHEMA_FILE="$schema_file" "$py_bin" -c '
import json
import os
import re
import sys
from collections import deque

def load_schema(path):
    with open(path, "r", encoding="utf-8") as fh:
        return json.load(fh)

def strip_md_item(line):
    s = line.strip()
    s = re.sub(r"^[-*]\s+\[[xX ]\]\s*", "", s)
    s = re.sub(r"^[-*]\s+", "", s)
    s = re.sub(r"^\d+\.\s+", "", s)
    return s.strip()

def strip_glob_line(line):
    s = strip_md_item(line)
    if len(s) >= 2 and s.startswith("`") and s.endswith("`"):
        s = s[1:-1].strip()
    return s

def is_placeholder(text):
    t = text.strip().lower()
    return t in ("", "_no response_", "no response")

def parse_markdown_contract(raw_text, title_override="", id_override=""):
    lines = raw_text.splitlines()
    detected_title = ""
    sections = {}
    current_key = None
    buf = []

    heading_map = {
        "work category": "work_category",
        "priority (0-9)": "priority",
        "priority": "priority",
        "objective": "objective",
        "expected outcome": "expected_outcome",
        "acceptance criteria": "acceptance_criteria",
        "invariants": "invariants",
        "allowed paths": "allowed_paths",
        "protected paths": "protected_paths",
        "held paths": "held_paths",
        "required checks": "required_checks",
        "task dependencies": "task_dependencies",
        "revision": "revision",
        "id": "id",
    }

    for raw in lines:
        line = raw.rstrip("\r")
        m_h3 = re.match(r"^###\s+(.+?)\s*$", line)
        if m_h3:
            if current_key is not None:
                sections[current_key] = list(buf)
            h_name = m_h3.group(1).strip().lower()
            current_key = heading_map.get(h_name)
            buf = []
            continue
        if current_key is None:
            m_h1 = re.match(r"^#\s+(.+?)\s*$", line)
            if m_h1 and not detected_title:
                detected_title = m_h1.group(1).strip()
            continue
        buf.append(line)

    if current_key is not None:
        sections[current_key] = list(buf)

    def section_text(key):
        raw_lines = sections.get(key, [])
        joined = "\n".join(raw_lines).strip()
        return "" if is_placeholder(joined) else joined

    def section_items(key, glob_mode=False):
        out = []
        for raw in sections.get(key, []):
            stripped = raw.strip()
            if not stripped or is_placeholder(stripped):
                continue
            item = strip_glob_line(stripped) if glob_mode else strip_md_item(stripped)
            if item and not is_placeholder(item):
                out.append(item)
        return out

    title = title_override.strip() if title_override else detected_title

    work_cat_raw = section_text("work_category")
    work_category = work_cat_raw.splitlines()[0].strip() if work_cat_raw else ""

    prio_raw = section_text("priority")
    if not prio_raw:
        priority = 0
    elif re.match(r"^-?\d+$", prio_raw.strip()):
        priority = int(prio_raw.strip())
    else:
        priority = prio_raw.strip()

    rev_raw = section_text("revision")
    if not rev_raw:
        revision = 1
    elif re.match(r"^-?\d+$", rev_raw.strip()):
        revision = int(rev_raw.strip())
    else:
        revision = rev_raw.strip()

    req_checks = []
    for item in section_items("required_checks", glob_mode=True):
        if item.lower() in ("none", "n/a"):
            continue
        req_checks.append(item)

    deps_raw = section_text("task_dependencies")
    deps = []
    if deps_raw and deps_raw.strip().lower() not in ("none", "n/a", "null"):
        for part in re.split(r"[,\n]+", deps_raw):
            tok = strip_md_item(part)
            if tok and tok.lower() not in ("none", "n/a", "_no response_"):
                deps.append(tok)

    contract = {
        "title": title,
        "objective": section_text("objective"),
        "expected_outcome": section_text("expected_outcome"),
        "acceptance_criteria": section_items("acceptance_criteria"),
        "invariants": section_items("invariants"),
        "allowed_paths": section_items("allowed_paths", glob_mode=True),
        "required_checks": req_checks,
        "work_category": work_category,
        "priority": priority,
        "task_dependencies": deps,
        "revision": revision,
    }

    if "protected_paths" in sections:
        contract["protected_paths"] = section_items("protected_paths", glob_mode=True)
    if "held_paths" in sections:
        contract["held_paths"] = section_items("held_paths", glob_mode=True)

    id_val = id_override.strip() if id_override else section_text("id")
    if id_val:
        if re.match(r"^[1-9]\d*$", id_val):
            contract["id"] = int(id_val)
        else:
            contract["id"] = id_val

    return contract

def parse_contract_text(raw_text, title_override="", id_override="", source_name="<input>"):
    stripped = raw_text.lstrip()
    if stripped.startswith("{"):
        try:
            obj = json.loads(raw_text)
        except Exception as exc:
            raise ValueError(f"{source_name}: invalid JSON: {exc}")
        if not isinstance(obj, dict):
            raise ValueError(f"{source_name}: contract JSON must be an object")
        out = dict(obj)
        if title_override:
            out["title"] = title_override
        if id_override:
            if re.match(r"^[1-9]\d*$", id_override):
                out["id"] = int(id_override)
            else:
                out["id"] = id_override
        out.setdefault("priority", 0)
        out.setdefault("task_dependencies", [])
        out.setdefault("revision", 1)
        return out
    return parse_markdown_contract(raw_text, title_override=title_override, id_override=id_override)

def check_schema_node(val, prop_schema, path):
    errors = []
    if "oneOf" in prop_schema:
        branch_ok = False
        for branch in prop_schema["oneOf"]:
            if not check_schema_node(val, branch, path):
                branch_ok = True
                break
        if not branch_ok:
            errors.append(f"{path}: does not match any allowed schema variant")
        return errors

    expected_type = prop_schema.get("type")
    if expected_type == "string":
        if not isinstance(val, str):
            errors.append(f"{path}: expected string")
            return errors
        if "minLength" in prop_schema and len(val) < prop_schema["minLength"]:
            ml = prop_schema["minLength"]
            errors.append(f"{path}: string shorter than minLength {ml}")
        if "maxLength" in prop_schema and len(val) > prop_schema["maxLength"]:
            xl = prop_schema["maxLength"]
            errors.append(f"{path}: string exceeds maxLength {xl}")
        if "enum" in prop_schema and val not in prop_schema["enum"]:
            allowed_vals = prop_schema["enum"]
            errors.append(f"{path}: value {val!r} not in {allowed_vals}")
        if "pattern" in prop_schema and not re.match(prop_schema["pattern"] + r"\Z", val):
            pat_str = prop_schema["pattern"]
            errors.append(f"{path}: value {val!r} fails pattern {pat_str}")
    elif expected_type == "integer":
        if isinstance(val, bool) or not isinstance(val, int):
            errors.append(f"{path}: expected integer")
            return errors
        if "minimum" in prop_schema and val < prop_schema["minimum"]:
            mn = prop_schema["minimum"]
            errors.append(f"{path}: integer {val} below minimum {mn}")
        if "maximum" in prop_schema and val > prop_schema["maximum"]:
            mx = prop_schema["maximum"]
            errors.append(f"{path}: integer {val} above maximum {mx}")
    elif expected_type == "array":
        if not isinstance(val, list):
            errors.append(f"{path}: expected array")
            return errors
        if "minItems" in prop_schema and len(val) < prop_schema["minItems"]:
            mi = prop_schema["minItems"]
            errors.append(f"{path}: array has fewer than {mi} items")
        item_schema = prop_schema.get("items")
        if item_schema:
            for idx, item in enumerate(val):
                errors.extend(check_schema_node(item, item_schema, f"{path}[{idx}]"))
    elif expected_type == "object":
        if not isinstance(val, dict):
            errors.append(f"{path}: expected object")
            return errors
        props = prop_schema.get("properties", {})
        for req in prop_schema.get("required", []):
            if req not in val:
                errors.append(f"{path}.{req}: missing required field")
        if prop_schema.get("additionalProperties") is False:
            for k in val.keys():
                if k not in props:
                    errors.append(f"{path}.{k}: additional property not allowed")
        for k, v in val.items():
            if k in props:
                errors.extend(check_schema_node(v, props[k], f"{path}.{k}"))
    return errors

def validate_path_safety(globs, field_name):
    errs = []
    for g in globs:
        if not isinstance(g, str):
            continue
        if g.startswith("/"):
            errs.append(f"{field_name}: leading / forbidden in {g!r}")
        if ".." in g.split("/"):
            errs.append(f"{field_name}: .. traversal forbidden in {g!r}")
    return errs

def compile_glob_nfa(pat, alphabet):
    # Returns (start_state, accept_states, transitions) where transitions[state][char_or_none] = set(next_states)
    if pat.startswith("./"):
        pat = pat[2:]
    if pat.endswith("/"):
        pat = pat + "**"

    tokens = []
    i = 0
    n = len(pat)
    while i < n:
        if pat.startswith("**/", i):
            tokens.append(("STAR_STAR_SLASH", None))
            i += 3
        elif pat.startswith("**", i):
            tokens.append(("STAR_STAR", None))
            i += 2
        elif pat[i] == "*":
            tokens.append(("STAR", None))
            i += 1
        elif pat[i] == "?":
            tokens.append(("QMARK", None))
            i += 1
        else:
            tokens.append(("LIT", pat[i]))
            i += 1

    transitions = {}
    def add_edge(u, sym, v):
        transitions.setdefault(u, {}).setdefault(sym, set()).add(v)

    next_id = 0
    def new_state():
        nonlocal next_id
        s = next_id
        next_id += 1
        return s

    start = new_state()
    cur = start
    non_slash = [c for c in alphabet if c != "/"]

    for kind, val in tokens:
        nxt = new_state()
        if kind == "LIT":
            add_edge(cur, val, nxt)
        elif kind == "QMARK":
            for c in non_slash:
                add_edge(cur, c, nxt)
        elif kind == "STAR":
            for c in non_slash:
                add_edge(cur, c, cur)
            add_edge(cur, None, nxt)
        elif kind == "STAR_STAR":
            for c in alphabet:
                add_edge(cur, c, cur)
            add_edge(cur, None, nxt)
        elif kind == "STAR_STAR_SLASH":
            # (?:.+/)? -> either skip directly to nxt, OR match >=1 char then / to nxt
            add_edge(cur, None, nxt)
            mid = new_state()
            for c in alphabet:
                add_edge(cur, c, mid)
                add_edge(mid, c, mid)
            add_edge(mid, "/", nxt)
        cur = nxt

    return start, {cur}, transitions

def eps_closure(states, transitions):
    stack = list(states)
    seen = set(states)
    while stack:
        s = stack.pop()
        for nxt in transitions.get(s, {}).get(None, ()):
            if nxt not in seen:
                seen.add(nxt)
                stack.append(nxt)
    return frozenset(seen)

def step_nfa(states, sym, transitions):
    out = set()
    for s in states:
        for nxt in transitions.get(s, {}).get(sym, ()):
            out.add(nxt)
    return eps_closure(out, transitions)

def globs_overlap(pat_a, pat_b):
    chars = (set(pat_a) | set(pat_b)) - {"*", "?", "/"}
    alphabet = sorted(chars) + ["\x00", "/"]
    s_a, acc_a, tr_a = compile_glob_nfa(pat_a, alphabet)
    s_b, acc_b, tr_b = compile_glob_nfa(pat_b, alphabet)

    init = (eps_closure({s_a}, tr_a), eps_closure({s_b}, tr_b))
    queue = deque([(init, False)])
    visited = {(init, False)}

    while queue:
        (st_a, st_b), non_empty = queue.popleft()
        if non_empty and (st_a & acc_a) and (st_b & acc_b):
            return True
        for c in alphabet:
            na = step_nfa(st_a, c, tr_a)
            if not na:
                continue
            nb = step_nfa(st_b, c, tr_b)
            if not nb:
                continue
            key = ((na, nb), True)
            if key not in visited:
                visited.add(key)
                queue.append(key)
    return False

def validate_single_contract(contract, schema, extra_protected):
    errs = check_schema_node(contract, schema, "contract")
    for field in ("allowed_paths", "protected_paths", "held_paths"):
        if field in contract and isinstance(contract[field], list):
            errs.extend(validate_path_safety(contract[field], field))
    errs.extend(validate_path_safety(extra_protected, "protected_paths"))

    if errs:
        return errs

    protected = list(extra_protected)
    for p in contract.get("protected_paths", []) or []:
        if p not in protected:
            protected.append(p)

    for allowed_g in contract.get("allowed_paths", []) or []:
        for prot_g in protected:
            if globs_overlap(allowed_g, prot_g):
                errs.append(
                    f"allowed_paths ({allowed_g}) overlaps protected_paths ({prot_g})"
                )
    return errs

def norm_node_id(raw_id):
    return str(raw_id).strip().lstrip("#")

def load_dag_contracts(dag_path, title_override="", id_override=""):
    nodes = []
    if os.path.isdir(dag_path):
        names = sorted(
            f for f in os.listdir(dag_path)
            if os.path.isfile(os.path.join(dag_path, f)) and f.endswith((".json", ".md"))
        )
        for idx, fname in enumerate(names):
            fpath = os.path.join(dag_path, fname)
            with open(fpath, "r", encoding="utf-8") as fh:
                raw = fh.read()
            stem = os.path.splitext(fname)[0]
            c = parse_contract_text(raw, source_name=fname)
            if "id" not in c:
                c["id"] = stem
            nodes.append((fpath, c))
        return nodes

    if not os.path.isfile(dag_path):
        raise ValueError(f"--dag path not found: {dag_path}")

    with open(dag_path, "r", encoding="utf-8") as fh:
        raw = fh.read()
    stripped = raw.lstrip()
    if not stripped.startswith(("[", "{")):
        c = parse_contract_text(raw, title_override=title_override, id_override=id_override, source_name=dag_path)
        if "id" not in c:
            c["id"] = os.path.splitext(os.path.basename(dag_path))[0]
        return [(dag_path, c)]

    data = json.loads(raw)
    if isinstance(data, list):
        for idx, item in enumerate(data):
            if not isinstance(item, dict):
                raise ValueError(f"{dag_path}[{idx}]: DAG entry must be a JSON object")
            c = dict(item)
            c.setdefault("priority", 0)
            c.setdefault("task_dependencies", [])
            c.setdefault("revision", 1)
            if "id" not in c:
                c["id"] = str(idx + 1)
            nodes.append((f"{dag_path}[{idx}]", c))
        return nodes

    if isinstance(data, dict):
        if "tasks" in data and isinstance(data["tasks"], list):
            for idx, item in enumerate(data["tasks"]):
                c = dict(item)
                c.setdefault("priority", 0)
                c.setdefault("task_dependencies", [])
                c.setdefault("revision", 1)
                if "id" not in c:
                    c["id"] = str(idx + 1)
                nodes.append((f"{dag_path}.tasks[{idx}]", c))
            return nodes
        if "title" in data and "objective" in data:
            c = dict(data)
            c.setdefault("priority", 0)
            c.setdefault("task_dependencies", [])
            c.setdefault("revision", 1)
            if "id" not in c:
                c["id"] = os.path.splitext(os.path.basename(dag_path))[0]
            return [(dag_path, c)]
        for k, item in data.items():
            if not isinstance(item, dict):
                raise ValueError(f"{dag_path}.{k}: DAG entry must be an object")
            c = dict(item)
            c.setdefault("priority", 0)
            c.setdefault("task_dependencies", [])
            c.setdefault("revision", 1)
            if "id" not in c:
                c["id"] = k
            nodes.append((f"{dag_path}.{k}", c))
        return nodes

    raise ValueError(f"{dag_path}: unsupported DAG JSON root type")

def detect_dag_cycle(contracts):
    graph = {}
    display = {}
    for c in contracts:
        if "id" not in c:
            continue
        raw_id = str(c["id"]).strip()
        nid = norm_node_id(raw_id)
        display.setdefault(nid, raw_id)
        deps = []
        for d in c.get("task_dependencies", []) or []:
            dn = norm_node_id(d)
            if dn:
                deps.append(dn)
        graph[nid] = deps

    # Check self-dependency even if single node without --dag
    for nid, deps in sorted(graph.items()):
        if nid in deps:
            lbl = display.get(nid, nid)
            return [lbl, lbl]

    state = {}  # 0/absent=unvisited, 1=visiting, 2=visited
    stack = []

    def dfs(u):
        state[u] = 1
        stack.append(u)
        for v in graph.get(u, []):
            if v not in graph:
                continue
            st = state.get(v, 0)
            if st == 1:
                idx = stack.index(v)
                cyc = [display.get(x, x) for x in stack[idx:]] + [display.get(v, v)]
                return cyc
            if st == 0:
                res = dfs(v)
                if res:
                    return res
        stack.pop()
        state[u] = 2
        return None

    for nid in sorted(graph.keys()):
        if state.get(nid, 0) == 0:
            res = dfs(nid)
            if res:
                return res
    return None

def inv_key(item):
    if isinstance(item, dict):
        return str(item.get("id", "")).strip()
    s = str(item).strip()
    m = re.match(r"^([A-Za-z0-9_.-]+)\s*:\s*(.*)$", s)
    if m:
        return m.group(1).strip()
    return s

def inv_display(item):
    if isinstance(item, dict):
        iid = str(item.get("id", "")).strip()
        desc = str(item.get("description", "")).strip()
        return f"{iid}: {desc}" if desc else iid
    return str(item).strip()

mode = sys.argv[1]
schema = load_schema(os.environ["SLOPHOUND_SCHEMA_FILE"])

if mode == "parse":
    in_path, title_ov, id_ov = sys.argv[2:5]
    if in_path == "-":
        raw = sys.stdin.read()
        src_name = "<stdin>"
    else:
        if not os.path.isfile(in_path):
            sys.stderr.write(f"slophound contract parse: file not found: {in_path}\n")
            sys.exit(2)
        with open(in_path, "r", encoding="utf-8") as fh:
            raw = fh.read()
        src_name = in_path
    try:
        contract = parse_contract_text(raw, title_override=title_ov, id_override=id_ov, source_name=src_name)
    except ValueError as exc:
        sys.stderr.write(f"slophound contract parse: {exc}\n")
        sys.exit(1)
    sys.stdout.buffer.write((json.dumps(contract, indent=2) + "\n").encode("utf-8"))
    sys.exit(0)

if mode == "validate":
    in_path, title_ov, id_ov, dag_path = sys.argv[2:6]
    extra_protected = [x for x in os.environ.get("SLOPHOUND_CONTRACT_PROTECTED", "").splitlines() if x.strip()]

    target_contract = None
    all_contracts = []

    if in_path:
        if in_path == "-":
            raw = sys.stdin.read()
            src_name = "<stdin>"
        else:
            if not os.path.isfile(in_path):
                sys.stderr.write(f"slophound contract validate: file not found: {in_path}\n")
                sys.exit(2)
            with open(in_path, "r", encoding="utf-8") as fh:
                raw = fh.read()
            src_name = in_path
        try:
            target_contract = parse_contract_text(raw, title_override=title_ov, id_override=id_ov, source_name=src_name)
        except ValueError as exc:
            sys.stderr.write(f"slophound contract validate: {exc}\n")
            sys.exit(1)

        errs = validate_single_contract(target_contract, schema, extra_protected)
        if errs:
            for e in errs:
                sys.stderr.write(f"slophound contract: {e}\n")
            sys.exit(1)
        all_contracts.append(target_contract)

    if dag_path:
        try:
            dag_nodes = load_dag_contracts(dag_path, title_override=title_ov, id_override=id_ov)
        except Exception as exc:
            sys.stderr.write(f"slophound contract validate: {exc}\n")
            sys.exit(2)

        seen_ids = set()
        if target_contract is not None and "id" in target_contract:
            seen_ids.add(norm_node_id(target_contract["id"]))

        for src_label, node_c in dag_nodes:
            nid = norm_node_id(node_c.get("id", "")) if "id" in node_c else ""
            if target_contract is not None and nid and nid in seen_ids:
                # Replace/dedup if same node was passed both directly and inside --dag
                continue
            errs = validate_single_contract(node_c, schema, extra_protected)
            if errs:
                for e in errs:
                    sys.stderr.write(f"slophound contract ({src_label}): {e}\n")
                sys.exit(1)
            all_contracts.append(node_c)
            if nid:
                seen_ids.add(nid)

    cycle = detect_dag_cycle(all_contracts)
    if cycle:
        sys.stderr.write("slophound contract: DAG cycle detected: " + " -> ".join(cycle) + "\n")
        sys.exit(1)

    if dag_path:
        sys.stdout.write(f"slophound contract: valid ({len(all_contracts)} node(s), acyclic DAG)\n")
    else:
        sys.stdout.write("slophound contract: valid\n")
    sys.exit(0)

if mode == "verify_init":
    ledger_path, contract_path, title_ov = sys.argv[2:5]
    contract_invs = []
    if contract_path:
        if not os.path.isfile(contract_path):
            sys.stderr.write(f"slophound verify init: contract not found: {contract_path}\n")
            sys.exit(2)
        with open(contract_path, "r", encoding="utf-8") as fh:
            raw = fh.read()
        try:
            c = parse_contract_text(raw, title_override=title_ov, source_name=contract_path)
        except ValueError as exc:
            sys.stderr.write(f"slophound verify init: {exc}\n")
            sys.exit(1)
        for item in c.get("invariants", []) or []:
            k = inv_key(item)
            if k:
                contract_invs.append({"key": k, "display": inv_display(item)})

    ledger = {
        "version": 1,
        "contract_path": contract_path or None,
        "contract_invariants": contract_invs,
        "blocks": {},
        "invariant_tests": {},
    }
    sys.stdout.buffer.write((json.dumps(ledger, indent=2) + "\n").encode("utf-8"))
    sys.exit(0)

if mode == "verify_record":
    ledger_path, block_name, state_txt, trans_txt, pre_txt, post_txt, fail_txt = sys.argv[2:9]
    raw_invs = [x.strip() for x in os.environ.get("SLOPHOUND_VERIFY_INVARIANTS", "").splitlines() if x.strip()]
    raw_tests = [x.strip() for x in os.environ.get("SLOPHOUND_VERIFY_TESTS", "").splitlines() if x.strip()]

    if not os.path.isfile(ledger_path):
        sys.stderr.write(f"slophound verify record: ledger not found: {ledger_path} (run verify init first)\n")
        sys.exit(1)
    try:
        with open(ledger_path, "r", encoding="utf-8") as fh:
            ledger = json.load(fh)
    except Exception as exc:
        sys.stderr.write(f"slophound verify record: invalid ledger JSON: {exc}\n")
        sys.exit(2)

    if not isinstance(ledger, dict) or "blocks" not in ledger or not isinstance(ledger["blocks"], dict):
        sys.stderr.write("slophound verify record: malformed ledger object\n")
        sys.exit(2)

    inv_keys = []
    for raw_i in raw_invs:
        k = inv_key(raw_i)
        if k and k not in inv_keys:
            inv_keys.append(k)

    if not inv_keys or not raw_tests:
        sys.stderr.write("slophound verify record: at least one invariant and one test are required\n")
        sys.exit(2)

    blocks = ledger["blocks"]
    existing = blocks.get(block_name, {})
    merged_invs = list(existing.get("invariants", []))
    for k in inv_keys:
        if k not in merged_invs:
            merged_invs.append(k)
    merged_tests = list(existing.get("tests", []))
    for t in raw_tests:
        if t not in merged_tests:
            merged_tests.append(t)

    blocks[block_name] = {
        "state": state_txt,
        "transitions": trans_txt,
        "preconditions": pre_txt,
        "postconditions": post_txt,
        "invariants": merged_invs,
        "failure_modes": fail_txt,
        "tests": merged_tests,
    }

    inv_tests = ledger.setdefault("invariant_tests", {})
    for k in inv_keys:
        lst = inv_tests.setdefault(k, [])
        for t in raw_tests:
            if t not in lst:
                lst.append(t)

    sys.stdout.buffer.write((json.dumps(ledger, indent=2) + "\n").encode("utf-8"))
    sys.exit(0)

if mode == "verify_check":
    ledger_path, contract_path, title_ov = sys.argv[2:5]
    if not os.path.isfile(ledger_path):
        sys.stderr.write(f"slophound verify check: ledger not found: {ledger_path}\n")
        sys.exit(1)
    try:
        with open(ledger_path, "r", encoding="utf-8") as fh:
            ledger = json.load(fh)
    except Exception as exc:
        sys.stderr.write(f"slophound verify check: invalid ledger JSON: {exc}\n")
        sys.exit(2)

    if not isinstance(ledger, dict) or not isinstance(ledger.get("blocks"), dict):
        sys.stderr.write("slophound verify check: malformed ledger object\n")
        sys.exit(2)

    blocks = ledger["blocks"]
    inv_tests = ledger.get("invariant_tests", {})
    if not isinstance(inv_tests, dict):
        inv_tests = {}

    if not blocks:
        sys.stderr.write("slophound verify check: no verification blocks recorded in ledger\n")
        sys.exit(1)

    failures = []
    declared_order = []
    declared_display = {}

    def add_declared(key, disp):
        if key and key not in declared_display:
            declared_order.append(key)
            declared_display[key] = disp

    for bname, bdata in sorted(blocks.items()):
        if not isinstance(bdata, dict):
            failures.append(f"block {bname}: invalid block entry")
            continue
        for req_field in ("state", "preconditions", "postconditions", "failure_modes"):
            if not str(bdata.get(req_field, "")).strip():
                failures.append(f"block {bname}: missing {req_field}")
        b_invs = bdata.get("invariants", [])
        b_tests = bdata.get("tests", [])
        if not isinstance(b_invs, list) or not b_invs:
            failures.append(f"block {bname}: no invariants declared")
        if not isinstance(b_tests, list) or not b_tests:
            failures.append(f"block {bname}: no passing tests recorded")
        if isinstance(b_invs, list):
            for k in b_invs:
                ks = inv_key(k)
                add_declared(ks, ks)

    for item in ledger.get("contract_invariants", []) or []:
        if isinstance(item, dict):
            k = str(item.get("key", "")).strip()
            disp = str(item.get("display", k)).strip()
            add_declared(k, disp)

    if contract_path:
        if not os.path.isfile(contract_path):
            sys.stderr.write(f"slophound verify check: contract not found: {contract_path}\n")
            sys.exit(2)
        with open(contract_path, "r", encoding="utf-8") as fh:
            raw = fh.read()
        try:
            c = parse_contract_text(raw, title_override=title_ov, source_name=contract_path)
        except ValueError as exc:
            sys.stderr.write(f"slophound verify check: {exc}\n")
            sys.exit(1)
        for item in c.get("invariants", []) or []:
            k = inv_key(item)
            if k:
                add_declared(k, inv_display(item))

    if not declared_order:
        failures.append("no invariants declared in ledger or contract")

    for k in declared_order:
        tests = [t for t in (inv_tests.get(k) or []) if isinstance(t, str) and t.strip()]
        if not tests:
            disp = declared_display.get(k, k)
            failures.append(f"unmapped invariant {disp} (0 passing tests recorded)")

    if failures:
        for f in failures:
            sys.stderr.write(f"slophound verify: {f}\n")
        sys.exit(1)

    sys.stdout.write(
        f"slophound verify: {len(declared_order)} invariant(s) verified across {len(blocks)} block(s)\n"
    )
    sys.exit(0)

sys.stderr.write(f"slophound contract: unknown internal mode: {mode}\n")
sys.exit(2)
' "$@"
}

contract__cmd_parse() {
  in_file=""
  title_ov=""
  id_ov=""
  out_file=""
  end_of_opts=0

  while [ "$#" -gt 0 ]; do
    arg=$1
    if [ "$end_of_opts" -eq 0 ]; then
      case "$arg" in
        --)
          end_of_opts=1
          shift
          continue
          ;;
        -h|--help)
          contract_usage
          return 0
          ;;
        --title)
          [ "$#" -ge 2 ] || { printf 'slophound contract parse: --title requires a value\n' >&2; return 2; }
          title_ov=$2
          shift 2
          continue
          ;;
        --id)
          [ "$#" -ge 2 ] || { printf 'slophound contract parse: --id requires a value\n' >&2; return 2; }
          id_ov=$2
          shift 2
          continue
          ;;
        --out)
          [ "$#" -ge 2 ] || { printf 'slophound contract parse: --out requires a value\n' >&2; return 2; }
          out_file=$2
          shift 2
          continue
          ;;
        -)
          ;;
        -*)
          printf 'slophound contract parse: unknown option: %s\n' "$arg" >&2
          return 2
          ;;
      esac
    fi

    if [ -n "$in_file" ]; then
      printf 'slophound contract parse: unexpected argument: %s\n' "$arg" >&2
      return 2
    fi
    in_file=$arg
    shift
  done

  if [ -z "$in_file" ]; then
    printf 'slophound contract parse: input file or - is required\n' >&2
    return 2
  fi

  norm_in=$(contract__normalize_path "$in_file")
  if [ -n "$out_file" ]; then
    norm_out=$(contract__normalize_path "$out_file")
    tmp_out=$(mktemp)
    set +e
    contract__run_python parse "$norm_in" "$title_ov" "$id_ov" > "$tmp_out"
    rc=$?
    set -e
    if [ "$rc" -ne 0 ]; then
      rm -f -- "$tmp_out"
      return "$rc"
    fi
    contract__write_atomic "$norm_out" "$tmp_out"
    rm -f -- "$tmp_out"
    return 0
  fi

  contract__run_python parse "$norm_in" "$title_ov" "$id_ov"
}

contract__cmd_validate() {
  in_file=""
  title_ov=""
  id_ov=""
  dag_path=""
  repo_dir="."
  repo_dir_set=0
  cli_protected=""
  end_of_opts=0

  while [ "$#" -gt 0 ]; do
    arg=$1
    if [ "$end_of_opts" -eq 0 ]; then
      case "$arg" in
        --)
          end_of_opts=1
          shift
          continue
          ;;
        -h|--help)
          contract_usage
          return 0
          ;;
        --title)
          [ "$#" -ge 2 ] || { printf 'slophound contract validate: --title requires a value\n' >&2; return 2; }
          title_ov=$2
          shift 2
          continue
          ;;
        --id)
          [ "$#" -ge 2 ] || { printf 'slophound contract validate: --id requires a value\n' >&2; return 2; }
          id_ov=$2
          shift 2
          continue
          ;;
        --dag)
          [ "$#" -ge 2 ] || { printf 'slophound contract validate: --dag requires a value\n' >&2; return 2; }
          dag_path=$2
          shift 2
          continue
          ;;
        --repo-dir)
          [ "$#" -ge 2 ] || { printf 'slophound contract validate: --repo-dir requires a value\n' >&2; return 2; }
          repo_dir=$2
          repo_dir_set=1
          shift 2
          continue
          ;;
        --protected)
          [ "$#" -ge 2 ] || { printf 'slophound contract validate: --protected requires a value\n' >&2; return 2; }
          if [ -z "$cli_protected" ]; then
            cli_protected=$2
          else
            cli_protected="${cli_protected}
$2"
          fi
          shift 2
          continue
          ;;
        -)
          ;;
        -*)
          printf 'slophound contract validate: unknown option: %s\n' "$arg" >&2
          return 2
          ;;
      esac
    fi

    if [ -n "$in_file" ]; then
      printf 'slophound contract validate: unexpected argument: %s\n' "$arg" >&2
      return 2
    fi
    in_file=$arg
    shift
  done

  if [ -z "$in_file" ] && [ -z "$dag_path" ]; then
    printf 'slophound contract validate: <file-or-dash> or --dag is required\n' >&2
    return 2
  fi

  norm_repo=$(contract__normalize_path "$repo_dir")
  all_protected=$cli_protected
  if [ -f "$norm_repo/.slophound.json" ] || [ "$repo_dir_set" -eq 1 ]; then
    if [ -f "$norm_repo/.slophound.json" ]; then
      config_load "$norm_repo" || return 2
      if [ -n "$SLOPHOUND_CFG_PROTECTED_PATHS" ]; then
        if [ -z "$all_protected" ]; then
          all_protected=$SLOPHOUND_CFG_PROTECTED_PATHS
        else
          all_protected="${all_protected}
$SLOPHOUND_CFG_PROTECTED_PATHS"
        fi
      fi
    fi
  fi

  norm_in=$(contract__normalize_path "$in_file")
  norm_dag=$(contract__normalize_path "$dag_path")

  SLOPHOUND_CONTRACT_PROTECTED="$all_protected" \
    contract__run_python validate "$norm_in" "$title_ov" "$id_ov" "$norm_dag"
}

cmd_contract() {
  if [ "$#" -eq 0 ]; then
    contract_usage >&2
    return 2
  fi

  sub=$1
  shift
  case "$sub" in
    -h|--help|help)
      contract_usage
      return 0
      ;;
    parse)
      contract__cmd_parse "$@"
      return $?
      ;;
    validate)
      contract__cmd_validate "$@"
      return $?
      ;;
    *)
      printf 'slophound contract: unknown subcommand: %s\n' "$sub" >&2
      contract_usage >&2
      return 2
      ;;
  esac
}

verify__cmd_init() {
  ledger_file=".slophound-ledger.json"
  contract_file=""
  title_ov=""

  while [ "$#" -gt 0 ]; do
    arg=$1
    case "$arg" in
      -h|--help)
        verify_usage
        return 0
        ;;
      --ledger)
        [ "$#" -ge 2 ] || { printf 'slophound verify init: --ledger requires a value\n' >&2; return 2; }
        ledger_file=$2
        shift 2
        ;;
      --contract)
        [ "$#" -ge 2 ] || { printf 'slophound verify init: --contract requires a value\n' >&2; return 2; }
        contract_file=$2
        shift 2
        ;;
      --title)
        [ "$#" -ge 2 ] || { printf 'slophound verify init: --title requires a value\n' >&2; return 2; }
        title_ov=$2
        shift 2
        ;;
      *)
        printf 'slophound verify init: unknown option: %s\n' "$arg" >&2
        return 2
        ;;
    esac
  done

  norm_ledger=$(contract__normalize_path "$ledger_file")
  norm_contract=$(contract__normalize_path "$contract_file")

  tmp_out=$(mktemp)
  set +e
  contract__run_python verify_init "$norm_ledger" "$norm_contract" "$title_ov" > "$tmp_out"
  rc=$?
  set -e
  if [ "$rc" -ne 0 ]; then
    rm -f -- "$tmp_out"
    return "$rc"
  fi
  contract__write_atomic "$norm_ledger" "$tmp_out"
  rm -f -- "$tmp_out"
  printf 'slophound verify: initialized ledger at %s\n' "$ledger_file"
  return 0
}

verify__append_csv_lines() {
  existing=$1
  csv_val=$2
  old_ifs=$IFS
  IFS=','
  for item in $csv_val; do
    if [ -n "$item" ]; then
      if [ -z "$existing" ]; then
        existing=$item
      else
        existing="${existing}
$item"
      fi
    fi
  done
  IFS=$old_ifs
  printf '%s' "$existing"
}

verify__cmd_record() {
  ledger_file=".slophound-ledger.json"
  block_name=""
  state_txt=""
  trans_txt=""
  pre_txt=""
  post_txt=""
  fail_txt=""
  inv_lines=""
  test_lines=""

  while [ "$#" -gt 0 ]; do
    arg=$1
    case "$arg" in
      -h|--help)
        verify_usage
        return 0
        ;;
      --ledger)
        [ "$#" -ge 2 ] || { printf 'slophound verify record: --ledger requires a value\n' >&2; return 2; }
        ledger_file=$2
        shift 2
        ;;
      --block)
        [ "$#" -ge 2 ] || { printf 'slophound verify record: --block requires a value\n' >&2; return 2; }
        block_name=$2
        shift 2
        ;;
      --state)
        [ "$#" -ge 2 ] || { printf 'slophound verify record: --state requires a value\n' >&2; return 2; }
        state_txt=$2
        shift 2
        ;;
      --transitions)
        [ "$#" -ge 2 ] || { printf 'slophound verify record: --transitions requires a value\n' >&2; return 2; }
        trans_txt=$2
        shift 2
        ;;
      --preconditions)
        [ "$#" -ge 2 ] || { printf 'slophound verify record: --preconditions requires a value\n' >&2; return 2; }
        pre_txt=$2
        shift 2
        ;;
      --postconditions)
        [ "$#" -ge 2 ] || { printf 'slophound verify record: --postconditions requires a value\n' >&2; return 2; }
        post_txt=$2
        shift 2
        ;;
      --failure-modes)
        [ "$#" -ge 2 ] || { printf 'slophound verify record: --failure-modes requires a value\n' >&2; return 2; }
        fail_txt=$2
        shift 2
        ;;
      --invariants)
        [ "$#" -ge 2 ] || { printf 'slophound verify record: --invariants requires a value\n' >&2; return 2; }
        inv_lines=$(verify__append_csv_lines "$inv_lines" "$2")
        shift 2
        ;;
      --test)
        [ "$#" -ge 2 ] || { printf 'slophound verify record: --test requires a value\n' >&2; return 2; }
        if [ -n "$2" ]; then
          if [ -z "$test_lines" ]; then
            test_lines=$2
          else
            test_lines="${test_lines}
$2"
          fi
        fi
        shift 2
        ;;
      *)
        printf 'slophound verify record: unknown option: %s\n' "$arg" >&2
        return 2
        ;;
    esac
  done

  if [ -z "$block_name" ] || [ -z "$state_txt" ] || [ -z "$pre_txt" ] || [ -z "$post_txt" ] || [ -z "$fail_txt" ] || [ -z "$inv_lines" ] || [ -z "$test_lines" ]; then
    printf 'slophound verify record: --block, --state, --preconditions, --postconditions, --invariants, --failure-modes, and --test are required\n' >&2
    return 2
  fi

  norm_ledger=$(contract__normalize_path "$ledger_file")
  tmp_out=$(mktemp)
  set +e
  SLOPHOUND_VERIFY_INVARIANTS="$inv_lines" \
  SLOPHOUND_VERIFY_TESTS="$test_lines" \
    contract__run_python verify_record "$norm_ledger" "$block_name" "$state_txt" "$trans_txt" "$pre_txt" "$post_txt" "$fail_txt" > "$tmp_out"
  rc=$?
  set -e
  if [ "$rc" -ne 0 ]; then
    rm -f -- "$tmp_out"
    return "$rc"
  fi
  contract__write_atomic "$norm_ledger" "$tmp_out"
  rm -f -- "$tmp_out"
  printf 'slophound verify: recorded block %s\n' "$block_name"
  return 0
}

verify__cmd_check() {
  ledger_file=".slophound-ledger.json"
  contract_file=""
  title_ov=""

  while [ "$#" -gt 0 ]; do
    arg=$1
    case "$arg" in
      -h|--help)
        verify_usage
        return 0
        ;;
      --ledger)
        [ "$#" -ge 2 ] || { printf 'slophound verify check: --ledger requires a value\n' >&2; return 2; }
        ledger_file=$2
        shift 2
        ;;
      --contract)
        [ "$#" -ge 2 ] || { printf 'slophound verify check: --contract requires a value\n' >&2; return 2; }
        contract_file=$2
        shift 2
        ;;
      --title)
        [ "$#" -ge 2 ] || { printf 'slophound verify check: --title requires a value\n' >&2; return 2; }
        title_ov=$2
        shift 2
        ;;
      *)
        printf 'slophound verify check: unknown option: %s\n' "$arg" >&2
        return 2
        ;;
    esac
  done

  norm_ledger=$(contract__normalize_path "$ledger_file")
  norm_contract=$(contract__normalize_path "$contract_file")
  contract__run_python verify_check "$norm_ledger" "$norm_contract" "$title_ov"
}

cmd_verify() {
  if [ "$#" -eq 0 ]; then
    verify_usage >&2
    return 2
  fi

  sub=$1
  shift
  case "$sub" in
    -h|--help|help)
      verify_usage
      return 0
      ;;
    init)
      verify__cmd_init "$@"
      return $?
      ;;
    record)
      verify__cmd_record "$@"
      return $?
      ;;
    check)
      verify__cmd_check "$@"
      return $?
      ;;
    *)
      printf 'slophound verify: unknown subcommand: %s\n' "$sub" >&2
      verify_usage >&2
      return 2
      ;;
  esac
}
