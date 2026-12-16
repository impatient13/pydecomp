# pydecomp

A self-contained tool that extracts PyInstaller executables and decompiles the embedded Python 3.12 bytecode back to source. Written in Go, no external dependencies, no network access.

## Features

- Locates the PyInstaller cookie and reads the CArchive table of contents (cookie formats 2.0 and 2.1+)
- Extracts the entry-point script, bundled modules and PYZ archives
- Rebuilds missing `.pyc` headers, using the magic number found in the PYZ when available
- Includes a full `marshal` reader, so PYZ tables of contents and code objects are parsed without Python installed
- Built-in decompiler for Python 3.12 bytecode, based on symbolic stack execution and control-flow reconstruction
- Optionally dumps embedded binaries and data files
- Path traversal protection: nothing is ever written outside the output directory

### Supported constructs

The decompiler reconstructs:

- `if` / `elif` / `else`, ternary expressions, chained comparisons, boolean operators
- `while` and `for` loops, `break` / `continue`
- `try` / `except` / `else` / `finally`, `with` (including multiple context managers)
- Functions, lambdas, classes, decorators, default values, keyword-only and positional-only arguments, annotations
- List, set and dict comprehensions, generator expressions
- f-strings, walrus operator, `assert`, `global` / `nonlocal`, `import` / `from ... import`
- Tuple unpacking, starred assignments, augmented assignments, slices

When a function cannot be reconstructed, it is replaced by a commented disassembly so the rest of the file is still usable.

## Requirements

- Go 1.21 or later

## Build

```
go build -o pydecomp .
```

## Usage

```
pydecomp [options] <executable>
```

| Option | Description |
| --- | --- |
| `-o <dir>` | Output directory (default: `<file>_extracted`) |
| `-list` | Print the table of contents only, without extracting |
| `-all` | Extract `.pyc` and `.pyz` contents, then decompile everything to `.py` |
| `-decompile` | Extract `.pyc` and `.pyz` contents (no decompilation) |
| `-pyc` | Extract only `.pyc` files (main script and modules) |
| `-pyz` | Extract only the contents of `.pyz` archives |
| `-data` | Also write embedded binaries and data files |

With no option, the tool behaves like `-decompile`. Options may be placed after the executable name.

### Examples

List the contents of an archive:

```
pydecomp -list app.exe
```

Extract and decompile everything:

```
pydecomp -all app.exe
```

Extract to a specific directory, including data files:

```
pydecomp -all -data -o out app.exe
```

## Output layout

```
<output>/
    pyc/     entry-point script and modules, as .pyc files
    pyz/     modules extracted from PYZ archives, as .pyc files
    data/    embedded binaries and data (only with -data)
    py/      decompiled Python source (only with -all)
```

PyInstaller's own bootstrap scripts (`pyi_*`, `pyiboot*`, `pyimod*`) are skipped during decompilation, and the probable entry point is printed at the end of extraction.

## Limitations

- Decompilation is supported for **Python 3.12 only**. Executables built with other Python versions are still extracted to `.pyc` files, which can be fed to another decompiler.
- PYZ archives encrypted with PyInstaller's `--key` option cannot be read.
- Executables that have been packed, modified or obfuscated may not contain a detectable PyInstaller signature.
- Decompilation is best-effort. Output is not guaranteed to be identical to the original source, and comments, formatting and some constructs (for example `match` statements and async comprehension edge cases) are not recovered.
- Functions that fail to decompile are emitted as commented disassembly. A summary of reconstructed versus failed functions is printed at the end of each run.

## Project structure

| File | Role |
| --- | --- |
| `main.go` | PyInstaller archive parsing, PYZ extraction, command-line interface |
| `pyobjects.go` | Python object model, `marshal` reader, `repr`-style formatting |
| `decomp.go` | Python 3.12 bytecode decoder and decompiler |
| `go.mod` | Module definition |

## Disclaimer

This tool is intended for recovering source code you own, security research, malware analysis and interoperability work. Make sure you have the right to analyze and decompile the software you use it on.
