#!/bin/sh
# Pull reports through the proxy; the key travels percent-encoded.
curl "https://proxy.example.com/v1/reports?{{env}}={{key:pct}}&format=json"
curl "https://proxy.example.com/v1/health?id={{decoy:uuid}}"
curl "https://proxy.example.com/v1/models?api_key={{key:pct}}"
curl "https://proxy.example.com/v1/docs?key={{decoy:placeholder}}"
