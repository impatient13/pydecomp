# pydecomp

A local PyInstaller extractor and Python bytecode decompiler written in Go. It reads the archive without running the target executable. No Python installation or external decompiler is required.

## Quick start

Install Go 1.21 or later and run these commands from the project directory.

```powershell
go run . -all app.exe
```

Open `app_extracted/py/` for the recovered source. The terminal prints the likely entry point. For example, `pyc/app.pyc` corresponds to `py/app.py`.

Use `go run .` to compile the entire package. Running `main.go` alone omits the other Go files.

## Build on Windows

```powershell
go build -o pydecomp.exe .
.\pydecomp.exe -list app.exe
.\pydecomp.exe -o recovered -all app.exe
```

## Options

| Flag | Action |
| --- | --- |
| `-all` | Extract bytecode and reconstruct Python source. |
| `-decompile` | Extract PYC and PYZ files only. This is the default. |
| `-pyc` | Extract entry scripts and top-level modules. |
| `-pyz` | Extract modules from embedded PYZ archives. |
| `-data` | Also extract bundled binaries and data. |
| `-list` | List archive entries without writing files. |
| `-o <folder>` | Set the output directory. |
| `-h` | Show help. |

## Output

The default folder is `<name>_extracted`. Repeated runs can overwrite existing files. Use a fresh output directory to keep previous results.

| Folder | Contents |
| --- | --- |
| `pyc/` | Entry scripts and modules as bytecode |
| `pyz/` | Bytecode from embedded archives |
| `py/` | Reconstructed Python files |
| `py/pyz/` | Reconstructed modules from PYZ archives |
| `data/` | Bundled files requested with `-data` |

Every generated Python file starts with this header.

```python
# Decompiled with pydecomp
# Github: https://github.com/impatient13/pydecomp
# Dev by vyv
```

## Compatibility

Opcode tables cover CPython 1.0 through 3.15. The test suite includes sample archives for Python 3.8 through 3.15. Support varies by version and bytecode pattern.

- `Files` counts generated files and errors. A generated file can contain incomplete functions.
- `Functions` counts reconstructed and skipped code blocks across the app and bundled libraries. Unsupported bodies contain `pass`. Keep the extracted bytecode for further inspection.
- Original comments and formatting cannot be recovered from bytecode. Review the reconstructed code before using it.

## Tests

```powershell
go test ./...
go vet ./...
```

[GitHub](https://github.com/impatient13/pydecomp) · Dev by vyv
