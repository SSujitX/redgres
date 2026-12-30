import os

from celery import Celery

prefix = os.environ["PREFIX"]
app = Celery("tasks", broker=os.environ["REDIS_URL"], backend=os.environ["REDIS_URL"])
app.conf.broker_transport_options = {"global_keyprefix": prefix + ":"}
app.conf.result_backend_transport_options = {"global_keyprefix": prefix + ":"}
app.conf.worker_send_task_events = True


@app.task
def add(a, b):
    return a + b


@app.task
def total(numbers):
    return sum(numbers)


@app.task(bind=True, default_retry_delay=0.2, max_retries=2)
def second_try(self):
    if self.request.retries == 0:
        raise self.retry()
    return self.request.retries
