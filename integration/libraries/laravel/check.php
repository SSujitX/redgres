<?php

// The work of a Laravel application, with the prefixes that the documentation of Redgres names.

use App\Mail;
use Illuminate\Support\Facades\Artisan;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\RateLimiter;
use Illuminate\Support\Facades\Redis;

putenv('REDIS_PREFIX='.getenv('PREFIX').':');
putenv('HORIZON_PREFIX='.getenv('PREFIX').':horizon:');
require __DIR__.'/vendor/autoload.php';
$app = require __DIR__.'/bootstrap/app.php';
$app->make(Illuminate\Contracts\Console\Kernel::class)->bootstrap();

function expect(string $what, mixed $wanted, mixed $got): void
{
    if ($wanted !== $got) {
        fwrite(STDERR, $what.': '.var_export($got, true).', and not '.var_export($wanted, true)."\n");
        exit(1);
    }
    echo "ok $what\n";
}

function artisan(string ...$words): void
{
    passthru('php artisan '.implode(' ', $words).' 2>&1', $code);
    expect('artisan '.$words[0], 0, $code);
}

Cache::put('page', ['title' => 'hello'], 60);
expect('the cache', [['title' => 'hello'], 7, false, 7], [Cache::get('page'), Cache::remember('n', 60, fn () => 7), Cache::add('n', 1, 60), (int) Cache::pull('n')]);
Cache::put('hits', 1);
expect('counters', [2, 1], [(int) Cache::increment('hits'), (int) Cache::decrement('hits')]);
Cache::putMany(['a' => 1, 'b' => 2], 60);
expect('several at once', ['a' => 1, 'b' => 2, 'none' => null], array_map(fn ($one) => $one === null ? null : (int) $one, Cache::many(['a', 'b', 'none'])));
Cache::tags(['people'])->put('ann', 1, 60);
Cache::tags(['people'])->flush();
expect('tags', null, Cache::tags(['people'])->get('ann'));
$lock = Cache::lock('one', 10);
expect('a lock', [true, false, true], [$lock->get(), Cache::lock('one', 10)->get(), $lock->release()]);
expect('flexible', 5, Cache::flexible('slow', [5, 10], fn () => 5));
expect('a limit of requests', [true, true, false], array_map(fn () => RateLimiter::attempt('sign-in', 2, fn () => true), [1, 2, 3]));
expect('throttle', 'in', Redis::throttle('gate')->allow(1)->every(5)->then(fn () => 'in', fn () => 'out'));
expect('a transaction', [true, 1], Redis::transaction(function ($all) {
    $all->set('t', 1);
    $all->sadd('t2', 1);
}));

Cache::forget('sent');
Mail::dispatch('ann');
Mail::dispatch('second-try');
Mail::dispatch('later')->delay(1);
artisan('queue:work', '--stop-when-empty', '--quiet');
sleep(2);
artisan('queue:work', '--stop-when-empty', '--quiet');
expect('jobs, a second try and a delay', 3, (int) Cache::get('sent'));

$horizon = proc_open('exec php artisan horizon --quiet', [2 => STDERR], $pipes);
foreach (range(1, 20) as $i) {
    Mail::dispatch("h$i");
}
for ($i = 0; $i < 150 && (int) Cache::get('sent') < 23; $i++) {
    usleep(200_000);
}
expect('jobs with Horizon', 23, (int) Cache::get('sent'));
artisan('horizon:status');
artisan('horizon:snapshot');
artisan('horizon:terminate');
expect('Horizon ends', 0, proc_close($horizon));

Mail::dispatch('waits');
artisan('queue:clear', '--force');
// It empties all of Redis, also what belongs to others.
$refused = false;
try {
    $refused = Artisan::call('cache:clear') !== 0;
} catch (RedisException $e) {
    $refused = str_contains($e->getMessage(), 'NOPERM');
}
expect('cache:clear is refused', true, $refused);
Cache::put('stays', 1);
echo "done\n";
