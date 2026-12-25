<?php

declare(strict_types=1);

namespace App;

final class Price
{
    /** Takes 10% off from 100 up. */
    public static function total(int $n): int
    {
        if ($n >= 100) {
            return intdiv($n * 9, 10);
        }

        return $n;
    }
}
