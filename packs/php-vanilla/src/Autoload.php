<?php
declare(strict_types=1);

namespace PhpVanilla\Guardrails;

final class Autoload
{
    private static bool $registered = false;

    public static function register(): void
    {
        if (self::$registered) {
            return;
        }
        self::$registered = true;

        $baseDir = __DIR__ . DIRECTORY_SEPARATOR;
        spl_autoload_register(static function (string $class) use ($baseDir): void {
            $prefix = 'PhpVanilla\\Guardrails\\';
            if (strncmp($class, $prefix, strlen($prefix)) !== 0) {
                return;
            }
            $relative = substr($class, strlen($prefix));
            $file = $baseDir . str_replace('\\', DIRECTORY_SEPARATOR, $relative) . '.php';
            if (is_file($file)) {
                require $file;
            }
        });
    }
}
