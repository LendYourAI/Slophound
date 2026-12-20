---
name: py-clean-slice
description: Use when adding, fixing, debugging, or refactoring Python modules, CLI tools, database queries, YAML loaders, or pytest suites.
---

# Python Clean Slice Playbook

Load this skill when modifying `.py` modules, CLI entrypoints, data access, or `pytest` suites.

## 1. Strict Typing & Zero Silencing
- Annotate all public function parameters and return values; run `mypy` or `pyright` cleanly without weakening `pyproject.toml` lint/type ignores.
- Never silence errors with bare `# type: ignore` or `# noqa` without an explicit bracketed error code (`# type: ignore[arg-type]`) or rule code + rationale (`SLOP-SILENCE`).
- Avoid wildcard imports (`from module import *`; `PY-WILDCARD-IMPORT`) and never use mutable default arguments (`def f(items=[]):`; `PY-MUTABLE-DEFAULT`)—use `None` and initialize inside the function body.

## 2. Security & Boundary Hygiene
- Never pass `shell=True` to `subprocess.run`, `Popen`, or `call` (`PY-SHELL-INJECT`); pass argument sequences directly (`["git", "status"]`).
- Never use `eval()`, `exec()`, `pickle.loads()`, or `yaml.load()` without `SafeLoader` / `yaml.safe_load()` (`PY-UNSAFE-EVAL`).
- Build SQL queries strictly with bound parameters (`%s` / `?` / named binds)—never f-strings or string formatting (`PY-FSTRING-SQL`).

## 3. Error Discipline & Testing
- Never write empty `except:` or bare `except Exception: pass` blocks (`SLOP-SWALLOW`); catch specific exception classes and propagate or log structured context.
- Remove `print()`, `breakpoint()`, and `pdb` traces (`SLOP-DEBUG`), plus placeholder `NotImplementedError` / `...` stubs in finished slices (`SLOP-STUB`).
- Keep `pytest` suites deterministic with `tmp_path`, explicit fixtures, and negative/boundary assertions in the owning module's test file—update or delete superseded tests when behavior changes, and never add bare skips or empty test functions (`SLOP-TEST-SKIP`, `SLOP-TEST-EMPTY`).
