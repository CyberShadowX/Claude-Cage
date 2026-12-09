import os
import shutil
import sys

root, listing = sys.argv[1], sys.argv[2]
pending = [line.strip() for line in open(listing, encoding="utf-8") if line.strip()]
for _ in range(6):
    remaining = []
    for rel in pending:
        path = os.path.join(root, rel)
        if os.path.isdir(path):
            continue
        target = open(path, encoding="utf-8").read().strip()
        source = os.path.normpath(os.path.join(os.path.dirname(path), target))
        source_rel = os.path.relpath(source, root).replace(os.sep, "/")
        if source_rel in pending and source_rel != rel:
            remaining.append(rel)
            continue
        os.remove(path)
        if os.path.isdir(source):
            shutil.copytree(source, path)
        else:
            shutil.copyfile(source, path)
    pending = remaining
print("unresolved:", pending)
