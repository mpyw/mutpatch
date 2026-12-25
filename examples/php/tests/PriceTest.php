<?php

declare(strict_types=1);

use App\Price;
use PHPUnit\Framework\TestCase;

final class PriceTest extends TestCase
{
    public function testTakesTenPercentOffFrom100Up(): void
    {
        self::assertSame(99, Price::total(99));
        self::assertSame(90, Price::total(100));
    }
}
