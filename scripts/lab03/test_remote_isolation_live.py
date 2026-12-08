#!/usr/bin/env python3
"""Live Lab 03 isolation experiment: synthetic notes, no model calls."""
import getpass
import json
import os
import sys
import uuid

from create_remote_memory import MCP, MCPError, TOKEN_FILE, TENANT, expect_denied

OTHER = "lab03-isolation"
OTHER_AGENT = "lab03-isolation-agent"
OTHER_TOKEN = TOKEN_FILE.with_name("isolation-token")


def require(condition, message):
    if not condition:
        raise MCPError(message)


def read_token(path):
    require(path.is_file() and not path.is_symlink() and not path.stat().st_mode & 0o077,
            "Missing or non-private token file: " + path.name)
    return path.read_text().strip()


def main():
    os.umask(0o077)
    a = read_token(TOKEN_FILE)
    if OTHER_TOKEN.exists():
        b = read_token(OTHER_TOKEN)
    else:
        admin = MCP("/mcp/admin", getpass.getpass("X-Ray admin token (hidden): ").strip())
        admin.initialize()
        agents = admin.call("agent_list", {})["agents"] or []
        require(not any(x["name"] == OTHER_AGENT for x in agents),
                "Isolation agent already exists without local token; inspect before rotation.")
        tenants = admin.call("tenant_list", {})["tenants"] or []
        if not any(x.get("key", x.get("Key")) == OTHER for x in tenants):
            admin.call("tenant_create", {"tenant": OTHER, "name": "Lab 03 Isolation"})
        issued = admin.call("agent_create", {"agent": OTHER_AGENT, "tenants": OTHER, "admin": False})
        b = issued["token"]
        with OTHER_TOKEN.open("x") as out:
            out.write(b + "\n")
        print("Isolation agent provisioned; token saved privately.")
    clients = [MCP("/mcp/t/" + TENANT, a), MCP("/mcp/t/" + OTHER, b)]
    for c in clients:
        schemas = {t["name"]: t["inputSchema"] for t in c.initialize()["tools"]}
        for tool, fields in {"remember": {"text", "title", "attrs"}, "recall": {"query"}, "forget": {"qn"}}.items():
            require(tool in schemas and fields <= set(schemas[tool].get("properties", {})),
                    "Unexpected live schema: " + tool)
    expect_denied(MCP("/mcp/t/" + OTHER, a), "Course token on isolation tenant")
    expect_denied(MCP("/mcp/t/" + TENANT, b), "Isolation token on course tenant")
    run = uuid.uuid4().hex
    texts = ["Synthetic course memory: blue telescope " + run,
             "Synthetic isolation memory: orange submarine " + run]
    maps = ["mem." + TENANT, "mem." + OTHER]
    qns = []
    for i, c in enumerate(clients):
        result = c.call("remember", {"text": texts[i], "title": "lab03-isolation-" + run,
                                     "attrs": "experiment=lab03-isolation,run=" + run})
        require(result["map"] == maps[i], "Unexpected write map")
        qns.append(result["qn"])
        print("remember PASS:", maps[i], result["qn"], "expires:", result.get("expires"))
    for i, c in enumerate(clients):
        # Positive control: exact note is present in its own tenant.
        own = c.call("recall", {"query": texts[i]})
        require(own["map"] == maps[i] and any(n["qn"] == qns[i] and n["text"] == texts[i]
                                               for n in own["notes"]), "Own note missing")
        # Cross-tenant query is deliberately executed on the allowed endpoint.
        foreign = c.call("recall", {"query": texts[1-i]})
        require(foreign["map"] == maps[i] and not any(n["qn"] == qns[1-i] or texts[1-i] in n["text"]
                                                       for n in foreign["notes"]), "Foreign note exposed")
        print("Own recall / foreign recall PASS:", maps[i])
    # Keep the fixtures for the separate restart and forget experiments.
    evidence = TOKEN_FILE.with_name("isolation-evidence-" + run + ".json")
    with evidence.open("x") as out:
        json.dump({"maps": maps, "qns": qns, "texts": texts}, out, indent=2)
    print("Synthetic fixtures retained:", evidence.name)
    print("LAB03 TENANT ISOLATION PASS (two endpoints, two identities, two notes).")


if __name__ == "__main__":
    try:
        main()
    except MCPError as exc:
        print("LAB03 ISOLATION PARTIAL:", exc, file=sys.stderr)
        sys.exit(1)
    except (OSError, ValueError, KeyError, TypeError) as exc:
        print("LAB03 ISOLATION PARTIAL:", type(exc).__name__,
              "Inspect existing records; no automatic rotation or retry.", file=sys.stderr)
        sys.exit(1)
