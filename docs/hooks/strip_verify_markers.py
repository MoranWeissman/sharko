"""MkDocs build hook: remove the install suite's verify markers from the built pages.

Why this exists
---------------
A code block in the docs can be marked with a comment line, right before the
fence, so that the install suite runs it (see "Commands the install suite runs"
in developer-guide/e2e-testing.md):

    <!-- verify: install-sharko -->

Python-Markdown passes an HTML comment through to the page. A reader sees
nothing, but the comment would stay in the page source. This hook takes the
comments out, so the built site holds no marker text at all.

Only a real comment is removed. A marker shown inside a code block is escaped
by then (``&lt;!--``), so the example on the developer page stays.

Pure stdlib, no pip dependency.
"""

import re

_MARKER = re.compile(r"[ \t]*<!--\s*verify:\s*[a-z0-9-]+\s*-->[ \t]*\n?")


def on_page_content(html, **kwargs):
    """Return the page content without verify marker comments."""
    return _MARKER.sub("", html)
