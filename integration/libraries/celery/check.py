"""The work of an application with Celery and with the cache of django-redis, with the prefix that the documentation of Redgres names."""

import os
import subprocess
import time

import django
from celery import chord, group
from django.conf import settings
from tasks import add, app, prefix, second_try, total

worker = subprocess.Popen(["celery", "-A", "tasks", "worker", "--concurrency", "2", "--loglevel", "WARNING", "--events"])
try:
    for _ in range(60):
        if app.control.inspect(timeout=1).ping():
            break
        assert worker.poll() is None, "the worker ended"
    assert add.delay(2, 3).get(timeout=20) == 5
    assert second_try.delay().get(timeout=20) == 1
    began = time.monotonic()
    assert add.apply_async((1, 1), countdown=1).get(timeout=20) == 2 and time.monotonic() - began >= 0.9
    print("ok a task, a second try and one that waits", flush=True)
    assert group(add.s(i, i) for i in range(20))().get(timeout=20) == [2 * i for i in range(20)]
    assert chord((add.s(i, 1) for i in range(10)), total.s())().get(timeout=20) == 55
    print("ok a group and a chord", flush=True)
    assert list(app.control.inspect(timeout=3).stats().values())[0]["pool"]
    never = add.apply_async((9, 9), countdown=60)
    never.revoke(terminate=True)
    assert app.control.broadcast("rate_limit", {"task_name": "tasks.add", "rate_limit": "100/s"}, reply=True, timeout=3)
    print("ok the remote control of the workers", flush=True)
finally:
    worker.terminate()
    worker.wait(20)

settings.configure(CACHES={"default": {"BACKEND": "django_redis.cache.RedisCache", "LOCATION": os.environ["REDIS_URL"], "KEY_PREFIX": prefix}})
django.setup()
from django.core.cache import cache  # noqa: E402
from redis.exceptions import NoPermissionError  # noqa: E402

cache.set("page", {"title": "hello"}, 60)
assert cache.get("page") == {"title": "hello"} and 0 < cache.ttl("page") <= 60
assert cache.add("page", 1) is False and cache.get_or_set("new", lambda: 7) == 7
cache.set("hits", 1)
assert cache.incr("hits") == 2 and cache.decr("hits") == 1
cache.set_many({"a": 1, "b": 2})
assert cache.get_many(["a", "b", "none"]) == {"a": 1, "b": 2}
with cache.lock("only-one", timeout=5):
    assert sorted(cache.iter_keys("*")) == ["a", "b", "hits", "new", "only-one", "page"]
assert cache.delete_pattern("*") == 5 and cache.get("a") is None
# One empties all of Redis, and the other looks through all of it at once.
for refused in cache.clear, lambda: cache.keys("*"):
    try:
        refused()
        raise SystemExit("Redis allowed what the documentation says it refuses")
    except NoPermissionError:
        pass
cache.set("stays", 1)
print("ok the cache of Django", flush=True)
print("done", flush=True)
