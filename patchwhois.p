#!/usr/bin/env python3
from pathlib import Path
import sys

target = Path("main.go")
if not target.exists():
    sys.exit("main.go not found in current directory")

src = target.read_text(encoding="utf-8")

old_auth_block = """\tif opts.Auth {
\t\tcreds, err := credentials()
\t\tif err != nil {
\t\t\treturn nil, err
\t\t}
\t\tfor k, v := range creds {
\t\t\theaders[k] = v
\t\t}
\t}"""

new_auth_block = """\tif opts.Auth {
\t\tcreds, err := credentials()
\t\tif err != nil {
\t\t\treturn nil, err
\t\t}
\t\tfor k, v := range creds {
\t\t\theaders[k] = v
\t\t}
\t} else if creds, err := credentials(); err == nil {
\t\tfor k, v := range creds {
\t\t\tif _, exists := headers[k]; !exists {
\t\t\t\theaders[k] = v
\t\t\t}
\t\t}
\t}"""

if old_auth_block not in src:
    sys.exit("Could not find expected auth block in main.go")

if "else if creds, err := credentials(); err == nil" in src:
    print("main.go already patched.")
    sys.exit(0)

patched = src.replace(old_auth_block, new_auth_block, 1)
target.write_text(patched, encoding="utf-8")
print("Patched main.go: optional credentials now sent for unauthenticated endpoints.")
