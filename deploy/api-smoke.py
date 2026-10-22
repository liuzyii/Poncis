#!/usr/bin/env python3
"""Read real saved data through the running API; never submit or modify business data."""

import argparse
import json
import os
from pathlib import Path
import sys
import time
from urllib.error import HTTPError, URLError
from urllib.request import Request, urlopen


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--url", default="http://127.0.0.1:8080")
    parser.add_argument("--token-file", type=Path, help="Bearer token (otherwise PONCIS_SMOKE_TOKEN)")
    parser.add_argument("--team", help="Existing readable team; defaults to the first visible team")
    parser.add_argument("--project", help="Existing project in that team; defaults to the first visible project")
    parser.add_argument("--pages", type=int, default=3, help="Page detail samples (default: 3)")
    parser.add_argument("--timeout", type=float, default=10, help="Maximum seconds for each request")
    args = parser.parse_args()
    if not 1 <= args.pages <= 20 or args.timeout <= 0:
        parser.error("pages must be 1..20 and timeout must be positive")
    token = args.token_file.read_text().strip() if args.token_file else os.getenv("PONCIS_SMOKE_TOKEN", "")
    if not token:
        parser.error("a normal authenticated session token is required")
    base = args.url.rstrip("/")
    checks = 0

    def read(path, shape, fields=()):
        nonlocal checks
        started = time.monotonic()
        request = Request(base + "/api" + path, headers={"Authorization": "Bearer " + token})
        try:
            with urlopen(request, timeout=args.timeout) as response:
                value = json.load(response)
        except HTTPError as error:
            # Response bodies may contain user text or signed storage links; never print them.
            raise RuntimeError(f"GET {path}: HTTP {error.code}") from None
        except (URLError, TimeoutError, json.JSONDecodeError) as error:
            raise RuntimeError(f"GET {path}: {type(error).__name__}") from None
        elapsed = time.monotonic() - started
        if not isinstance(value, shape) or any(field not in value for field in fields):
            raise RuntimeError(f"GET {path}: response contract mismatch")
        if elapsed > args.timeout:
            raise RuntimeError(f"GET {path}: exceeded {args.timeout}s")
        checks += 1
        print(f"PASS {elapsed:.3f}s GET {path}", flush=True)
        return value

    read("/me", dict, ("id", "name"))
    teams = read("/teams?limit=500", list)
    selected_team = args.team
    if args.project:
        selected = read(f"/projects/{args.project}", dict, ("project", "permissions"))["project"]
        if selected_team and selected_team != selected["team_id"]:
            raise RuntimeError("Selected project belongs to a different team")
        selected_team = selected["team_id"]
    team = next((item for item in teams if not selected_team or item["id"] == selected_team), None)
    if not team:
        raise RuntimeError("No readable team found; this run cannot verify the business journey")
    team_id = team["id"]
    read(f"/me/team?team_id={team_id}", dict, ("id",))
    read(f"/teams/{team_id}/members?limit=500", list)
    read(f"/project-sets?team_id={team_id}&limit=500", list)
    projects = read(f"/projects?team_id={team_id}&limit=500", list)
    project = next((item for item in projects if not args.project or item["id"] == args.project), None)
    if not project:
        raise RuntimeError("No readable project found; this run cannot verify saved pages")
    project_id, work_id = project["id"], project["project_set_id"]
    read(f"/me/recent-projects?team_id={team_id}", list)
    read(f"/project-sets/{work_id}", dict, ("project_set", "permissions"))
    read(f"/projects/{project_id}", dict, ("project", "permissions"))
    read(f"/projects/{project_id}/progress", dict, ("required_count", "translated_count", "proofread_count"))
    read(f"/projects/{project_id}/statistics", dict, ("page_count", "source_count", "storage_bytes"))
    pages = read(f"/projects/{project_id}/pages", list)
    if not pages:
        raise RuntimeError("Selected project has no saved pages; choose --project with real content")
    samples = min(args.pages, len(pages))
    for index in range(samples):
        # Cover the beginning, middle and end rather than just blank title pages.
        page = pages[index * (len(pages) - 1) // max(1, samples - 1)]
        page_id = page["id"]
        detail = read(f"/pages/{page_id}", dict, ("page", "sources"))
        read(f"/projects/{project_id}/progress?scope_page_id={page_id}", dict, ("required_count",))
        if detail["sources"]:
            source_id = detail["sources"][0]["id"]
            read(f"/sources/{source_id}/translations?limit=20", list)
            read(f"/sources/{source_id}/proofs?limit=20", list)
            read(f"/sources/{source_id}/comments", list)
        if page.get("asset_id"):
            read(f"/assets/{page['asset_id']}/access", dict, ("url",))
    read(f"/projects/{project_id}/terms", dict, ("base", "terms"))
    read(f"/projects/{project_id}/exports?limit=20", list)
    for scope in ("", f"&project_set_id={work_id}", f"&project_id={project_id}",
                  f"&project_id={project_id}&page_id={pages[0]['id']}"):
        read(f"/tasks?team_id={team_id}&limit=20{scope}", dict, ("items",))
    print(f"PASS {checks} real authenticated API reads; no business data was changed")


if __name__ == "__main__":
    try:
        main()
    except (RuntimeError, OSError) as error:
        print(f"FAIL {error}", file=sys.stderr)
        sys.exit(1)
