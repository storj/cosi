#!/usr/bin/env python3
"""Inject environment variables into the storj-cosi-driver deployment manifest.

Usage: kustomize build ... | python3 inject_env.py KEY=VALUE [KEY=VALUE ...]
"""
import sys
import yaml

env_pairs = []
for arg in sys.argv[1:]:
    key, _, value = arg.partition("=")
    if key and value:
        env_pairs.append({"name": key, "value": value})

docs = list(yaml.safe_load_all(sys.stdin))
for doc in docs:
    if doc and doc.get("kind") == "Deployment" and doc["metadata"]["name"] == "storj-cosi-driver":
        for c in doc["spec"]["template"]["spec"]["containers"]:
            if c["name"] == "storj-cosi-driver":
                c.setdefault("env", []).extend(env_pairs)
for doc in docs:
    if doc:
        print("---")
        print(yaml.dump(doc, default_flow_style=False))
