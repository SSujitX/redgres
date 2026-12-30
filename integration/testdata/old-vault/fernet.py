"""The cipher of the older console: `_cipher` of modules/credential_vault.py at 1c3e8e2.

Takes {"secret", "encrypt": [...], "decrypt": [...]} and answers with both lists done.
"""

import base64
import hashlib
import json
import sys

from cryptography.fernet import Fernet

request = json.load(sys.stdin)
derived_key = hashlib.sha256(
    f"database-console-vault-v1:{request['secret']}".encode("utf-8")
).digest()
cipher = Fernet(base64.urlsafe_b64encode(derived_key))
json.dump(
    {
        "encrypted": [cipher.encrypt(p.encode("utf-8")).decode("ascii") for p in request["encrypt"]],
        "decrypted": [cipher.decrypt(t.encode("ascii")).decode("utf-8") for t in request["decrypt"]],
    },
    sys.stdout,
)
