"""Application settings."""
import os

DEBUG = True
{{env}} = "{{key}}"
SECRET_KEY_EXAMPLE = "{{decoy}}"
BUILD_HASH = "{{decoy:hash}}"
os.environ.setdefault("{{env}}", "{{key}}")
ALLOWED_HOSTS = ["localhost"]
REQUEST_NAMESPACE = "{{decoy:uuid}}"
