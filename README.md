# Cryptelligence

A terminal app for reading, writing and protecting markdown files, built with
Go and [Bubble Tea](https://github.com/charmbracelet/bubbletea).

- Browse a folder for markdown (`.md`, `.markdown`, …) and encrypted (`.enc`) files
- Read markdown rendered with [Glamour](https://github.com/charmbracelet/glamour)
- Edit in a built-in editor and save with `ctrl+s`
- Encrypt a document with a password, change the password, or write a decrypted copy
- Open encrypted files by entering the right password; a wrong password is rejected

## Build and run

Requires Go 1.24 or newer.

```sh
go mod tidy          # downloads dependencies and writes go.sum
go build -o cryptelligence.exe .   # on Windows; use -o cryptelligence elsewhere
```

```sh
cryptelligence                    # browse the current folder
cryptelligence C:\notes           # browse another folder
cryptelligence notes.md           # open a file directly
cryptelligence secrets.md.enc     # open an encrypted file (asks for the password)
cryptelligence new-idea.md        # a path that does not exist starts a new document
cryptelligence -style dracula     # themes: auto, dark, light, dracula, tokyo-night, pink, ascii, notty
```

Use a modern terminal (Windows Terminal, iTerm2, any Linux terminal) for the best rendering.

## Keys

**File browser**

| Key | Action |
| --- | --- |
| `↑`/`↓`, `k`/`j` | move |
| `enter`, `→` | open file or folder |
| `←`, `backspace` | parent folder |
| `n` | new document (end the name with `.enc` to make it encrypted) |
| `a` | toggle showing all files |
| `r` | refresh |
| `q` | quit |

**Viewer**

| Key | Action |
| --- | --- |
| `↑`/`↓`, `pgup`/`pgdn`, `space`, `g`/`G` | scroll |
| `e` | edit |
| `ctrl+s` | save (encrypted documents are re-encrypted) |
| `x` | plain document: encrypt to `name.md.enc` (then optionally delete the original) <br> encrypted document: change password |
| `d` | encrypted document: write a decrypted copy (`name.md.enc` → `name.md`) |
| `esc`, `q` | back to the browser |
| `ctrl+c` | quit |

**Editor**

| Key | Action |
| --- | --- |
| `ctrl+s` | save |
| `esc` | back to the rendered preview |
| `ctrl+home` / `ctrl+end` | start / end of document |
| `ctrl+c` | quit |

You are always asked before unsaved changes are thrown away.

## How encryption works

- The key is derived from your password with **Argon2id** (3 passes, 64 MiB, 4 lanes,
  following RFC 9106) and a random 16-byte salt.
- The document is encrypted with **AES-256-GCM** using a random 12-byte nonce.
- A new salt and nonce are generated on every save.
- The file header (format version, KDF parameters, salt, nonce) is authenticated, so any
  change to the file is detected. A wrong password and a tampered file give the same error.
- Encrypted files are recognised by their `CRYPTELL` header, not by their name.

File layout:

```
"CRYPTELL" | version (1) | kdf (1) | time (4) | memory KiB (4) | threads (1) | salt (16) | nonce (12) | ciphertext + tag
```

### Things to know

- **There is no password recovery.** If you forget the password, the contents are gone.
- While an encrypted document is open, its password stays in memory so saving can
  re-encrypt it. It is wiped when you close the document, but Go cannot guarantee that
  no other copies exist in memory.
- Decrypted text is never written to disk unless you save a decrypted copy with `d`.
- "Delete the unencrypted original" removes the file normally; it does not securely shred
  it, and copies may remain in backups, cloud sync history or the Recycle Bin.
- Files are written atomically (temporary file + rename), so a crash never leaves a
  half-written document. Windows line endings (CRLF) are preserved.

## Project layout

```
main.go                   command-line flags and start-up
internal/vault/           encryption, file format, atomic writes (+ tests)
internal/ui/model.go      Bubble Tea model: screens, prompts, background jobs
internal/ui/browser.go    file browser
internal/ui/prompt.go     password / file name / yes-no dialogs
internal/ui/styles.go     colours and styles
internal/ui/model_test.go end-to-end tests of the UI flows
```

Run the tests with `go test ./...`.
