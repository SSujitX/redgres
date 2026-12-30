FROM python:3.14.11-slim@sha256:6d1ef73b35eb9aa9e2e268517bc82e2e8ec7a74dbac397b46c70b020331084d0
WORKDIR /check
COPY requirements.txt ./
RUN pip install --no-cache-dir --no-deps --disable-pip-version-check --root-user-action=ignore -r requirements.txt
COPY tasks.py check.py ./
CMD ["python", "check.py"]
