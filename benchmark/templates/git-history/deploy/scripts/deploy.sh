#!/bin/sh
set -eu
export {{env}}="{{key}}"
export RELEASE="{{decoy:uuid}}"
./bin/migrate
curl -fsS -H "Authorization: Bearer {{key}}" https://api.example.com/v1/models
echo "docs use {{decoy:placeholder}}"
