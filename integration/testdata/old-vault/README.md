# A vault of the older console

For `TestLiveOldVault`. Every name, password and secret here is invented.

- `vault.sql` is `public.project_credentials` as the older console made and filled it: `store_role_password` of `modules/credential_vault.py` at `1c3e8e2`, unchanged, with Python 3.12, `cryptography==49.0.0` and `psycopg==3.3.4` against PostgreSQL 17.12, then `pg_dump --column-inserts` without its settings. `app_shop` was written twice, like after a rotation. `app_gone` has no role any more.
- `expected.json` has the passwords that were given to it, and its `SESSION_SECRET`.
- `fernet.py` is the cipher of the older console, for the way back: what Redgres writes is read by Python, and the other way round. The test starts it with the interpreter that `REDGRES_TEST_PYTHON` names and leaves that part out without it. `requirements.txt` pins what it needs.
