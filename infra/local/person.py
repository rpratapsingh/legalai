"""A person using the app through the real gateway, for the local flow tests."""

import html
import http.cookiejar
import json
import os
import re
import urllib.error
import urllib.parse
import urllib.request

BASE = os.environ.get("LEGALAI_URL", "http://127.0.0.1:8080")


class Person:
    def __init__(self):
        self.jar = http.cookiejar.CookieJar()
        self.web = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(self.jar))

    def call(self, method, path, body=None, headers=None):
        data = json.dumps(body).encode() if body is not None else None
        all_headers = {"Content-Type": "application/json", **(headers or {})}
        request = urllib.request.Request(BASE + path, data, all_headers, method=method)
        try:
            with self.web.open(request, timeout=15) as r:
                text = r.read().decode()
                return r.status, json.loads(text) if text else None
        except urllib.error.HTTPError as e:
            return e.code, e.read().decode()

    def sign_in(self, name, password="local-only", email=None):
        """With an address, as on the sign-in page: it decides which firm's login opens."""
        form = urllib.parse.urlencode({"email": email}).encode() if email else None
        page = self.web.open(BASE + "/api/core/v1/auth/login", form, timeout=15)
        action = html.unescape(re.search(r'<form[^>]*action="([^"]+)"', page.read().decode()).group(1))
        form = urllib.parse.urlencode(
            {"login": name if "@" in name else f"{name}@example.test", "password": password}
        ).encode()
        try:
            self.web.open(urllib.parse.urljoin(page.url, action), form, timeout=15)
        except urllib.error.HTTPError as e:
            # 404: the home page does not exist until the web app is built.
            # 401: the login page answers this way to a wrong password.
            if e.code not in (401, 404):
                raise
        return self

    def stream(self, path, last=None):
        """Yields (event, data) pairs from a server-sent event stream."""
        headers = {"Last-Event-ID": str(last)} if last else {}
        with self.web.open(urllib.request.Request(BASE + path, headers=headers), timeout=60) as r:
            event = None
            for line in r:
                line = line.decode().rstrip("\n")
                if line.startswith("event: "):
                    event = line[7:]
                elif line.startswith("data: "):
                    yield event, json.loads(line[6:])
