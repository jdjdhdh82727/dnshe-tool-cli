#!/usr/bin/env python3
from pathlib import Path
import sys

target = Path("main.go")
if not target.exists():
    sys.exit("main.go not found")

src = target.read_text(encoding="utf-8")

old = (
    '\trootCmd.SetVersionTemplate("{{.Version}}\\n")\n'
    '\trootCmd.PersistentFlags().BoolP("version", "v", false, "version for dnshe-tool")\n'
    '\trootCmd.Flags().Lookup("version").Hidden = true\n'
)

new = (
    '\trootCmd.SetVersionTemplate("{{.Version}}\\n")\n'
    '\tif vf := rootCmd.Flags().Lookup("version"); vf != nil {\n'
    '\t\tvf.Shorthand = "v"\n'
    '\t\tvf.Hidden = true\n'
    '\t}\n'
)

if old not in src:
    sys.exit("Expected version flag block not found in main.go")

target.write_text(src.replace(old, new, 1), encoding="utf-8")
print("Patched main.go successfully.")
