from vendor_sdk import Client

client = Client(api_key="{{key}}")
example = Client(api_key="{{decoy:near-miss}}")


def ask(prompt: str) -> str:
    return client.complete(prompt)
