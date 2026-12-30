<?php

namespace App;

use Illuminate\Contracts\Queue\ShouldQueue;
use Illuminate\Foundation\Queue\Queueable;
use Illuminate\Support\Facades\Cache;
use RuntimeException;

class Mail implements ShouldQueue
{
    use Queueable;

    public $tries = 2;

    public function __construct(public string $to) {}

    public function handle(): void
    {
        if ($this->to === 'second-try' && $this->attempts() === 1) {
            throw new RuntimeException('the first try fails');
        }
        Cache::increment('sent');
    }
}
