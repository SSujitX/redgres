// The work of a BullMQ application, with the prefix that the documentation of Redgres names.
import assert from "node:assert/strict";
import { setTimeout as pause } from "node:timers/promises";
import { FlowProducer, Queue, QueueEvents, Worker } from "bullmq";
import { Redis } from "ioredis";

const connection = new Redis(process.env.REDIS_URL, { maxRetriesPerRequest: null });
const options = { connection, prefix: `${process.env.PREFIX}:bull` };
const queue = new Queue("mails", options);
const events = new QueueEvents("mails", options);
await events.waitUntilReady();
const heard = [];
events.on("completed", ({ jobId }) => heard.push(jobId));

const done = [];
const worker = new Worker(
  "mails",
  async (job) => {
    if (job.name === "second-try" && job.attemptsMade === 0) {
      throw new Error("the first try fails");
    }
    await job.updateProgress(50);
    await job.log("sent");
    done.push(job.name);
    return `sent ${job.data.to}`;
  },
  { ...options, concurrency: 5, limiter: { max: 100, duration: 1000 } },
);
worker.on("error", (error) => {
  throw error;
});

const job = await queue.add("welcome", { to: "ann" });
assert.equal(await job.waitUntilFinished(events, 10_000), "sent ann");
await (await queue.add("second-try", { to: "bob" }, { attempts: 2, backoff: { type: "exponential", delay: 50 } })).waitUntilFinished(events, 10_000);
await (await queue.add("later", { to: "cy" }, { delay: 300, priority: 2 })).waitUntilFinished(events, 10_000);
await Promise.all((await queue.addBulk(Array.from({ length: 50 }, (_, i) => ({ name: "many", data: { to: i } })))).map((one) => one.waitUntilFinished(events, 10_000)));
console.log("ok jobs, a second try, a delay, a priority and 50 at once");

await queue.upsertJobScheduler("each", { every: 200 }, { name: "each", data: { to: "all" } });
while (done.filter((name) => name === "each").length < 2) {
  await pause(50);
}
assert.equal(await queue.removeJobScheduler("each"), true);
console.log("ok a job that comes back");

const flow = new FlowProducer(options);
const tree = await flow.add({ name: "parent", queueName: "mails", data: { to: "p" }, children: [{ name: "child", queueName: "mails", data: { to: "c" } }] });
await tree.job.waitUntilFinished(events, 10_000);
assert.deepEqual(Object.values(await tree.job.getChildrenValues()), ["sent c"]);
console.log("ok a job that waits for another");

await queue.pause();
const waits = await queue.add("waits", { to: "x" });
await pause(200);
assert.equal(await waits.isCompleted(), false);
await queue.resume();
await waits.waitUntilFinished(events, 10_000);
assert.ok((await queue.getJobCounts("completed", "failed")).completed > 50);
assert.equal((await queue.getJobLogs(job.id)).count, 1);
await queue.clean(0, 10, "completed");
assert.ok(heard.includes(job.id));
console.log("ok pause, counts, logs and events");

// It asks for the connections of everybody, and Redgres never allows that.
await assert.rejects(queue.getWorkers(), /NOPERM/);
await worker.close();
await queue.obliterate({ force: true });
await queue.add("stays", { to: "z" });
await Promise.all([queue.close(), events.close(), flow.close()]);
await connection.quit();
console.log("done");
