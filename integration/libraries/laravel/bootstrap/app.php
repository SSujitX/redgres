<?php

return Illuminate\Foundation\Application::configure(basePath: dirname(__DIR__))
    ->withProviders([Laravel\Horizon\HorizonServiceProvider::class])
    ->withMiddleware(fn () => null)->withExceptions(fn () => null)->create();
