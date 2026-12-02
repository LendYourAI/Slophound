<?php
declare(strict_types=1);

namespace PhpVanilla\Guardrails;

use InvalidArgumentException;

final class Config
{
    /** @var array<string, mixed> */
    private array $data;

    /**
     * @param array<string, mixed> $data
     */
    private function __construct(array $data)
    {
        $this->data = $data;
    }

    public static function load(string $repoDir, ?string $configPath): self
    {
        $examplePath = dirname(__DIR__) . DIRECTORY_SEPARATOR . 'guardrails.config.example.php';
        if (!is_file($examplePath)) {
            throw new InvalidArgumentException("Missing default config template: {$examplePath}");
        }
        $defaults = require $examplePath;
        if (!is_array($defaults)) {
            throw new InvalidArgumentException('Default config template must return an array.');
        }

        $targetPath = null;
        if ($configPath !== null && $configPath !== '') {
            $targetPath = $configPath;
            if (!is_file($targetPath)) {
                throw new InvalidArgumentException("Config file not found: {$targetPath}");
            }
        } else {
            $candidate = rtrim($repoDir, '/\\') . DIRECTORY_SEPARATOR . 'guardrails.config.php';
            if (is_file($candidate)) {
                $targetPath = $candidate;
            }
        }

        if ($targetPath === null) {
            return new self($defaults);
        }

        $loaded = require $targetPath;
        if (!is_array($loaded)) {
            throw new InvalidArgumentException("Config file must return an array: {$targetPath}");
        }

        return new self(self::mergeRecursive($defaults, $loaded));
    }

    /**
     * @param array<string, mixed> $base
     * @param array<string, mixed> $override
     * @return array<string, mixed>
     */
    private static function mergeRecursive(array $base, array $override): array
    {
        foreach ($override as $key => $value) {
            if (is_array($value) && isset($base[$key]) && is_array($base[$key]) && !self::isListArray($value)) {
                /** @var array<string, mixed> $baseSub */
                $baseSub = $base[$key];
                /** @var array<string, mixed> $overrideSub */
                $overrideSub = $value;
                $base[$key] = self::mergeRecursive($baseSub, $overrideSub);
            } else {
                $base[$key] = $value;
            }
        }
        return $base;
    }

    /**
     * @param array<mixed> $arr
     */
    private static function isListArray(array $arr): bool
    {
        $expected = 0;
        foreach ($arr as $key => $_) {
            if ($key !== $expected) {
                return false;
            }
            $expected++;
        }
        return true;
    }

    /**
     * @param list<string> $default
     * @return list<string>
     */
    public function stringList(string $dotKey, array $default = []): array
    {
        $val = $this->get($dotKey, $default);
        if (!is_array($val)) {
            return $default;
        }
        $out = [];
        foreach ($val as $item) {
            if (is_string($item) && $item !== '') {
                $out[] = str_replace('\\', '/', $item);
            }
        }
        return $out;
    }

    /**
     * @param list<string> $default
     * @return list<string>
     */
    public function rawStringList(string $dotKey, array $default = []): array
    {
        $val = $this->get($dotKey, $default);
        if (!is_array($val)) {
            return $default;
        }
        $out = [];
        foreach ($val as $item) {
            if (is_string($item) && $item !== '') {
                $out[] = $item;
            }
        }
        return $out;
    }

    public function string(string $dotKey, string $default = ''): string
    {
        $val = $this->get($dotKey, $default);
        return is_string($val) ? $val : $default;
    }

    public function bool(string $dotKey, bool $default = false): bool
    {
        $val = $this->get($dotKey, $default);
        return is_bool($val) ? $val : $default;
    }

    /**
     * @return array<string, list<string>>
     */
    public function dependsOnMap(): array
    {
        $val = $this->get('dependsOn', []);
        if (!is_array($val)) {
            return [];
        }
        $out = [];
        foreach ($val as $module => $deps) {
            if (!is_string($module) || !is_array($deps)) {
                continue;
            }
            $list = [];
            foreach ($deps as $dep) {
                if (is_string($dep) && $dep !== '') {
                    $list[] = $dep;
                }
            }
            $out[$module] = $list;
        }
        return $out;
    }

    /**
     * @param mixed $default
     * @return mixed
     */
    public function get(string $dotKey, $default = null)
    {
        $parts = explode('.', $dotKey);
        $cursor = $this->data;
        foreach ($parts as $part) {
            if (!is_array($cursor) || !array_key_exists($part, $cursor)) {
                return $default;
            }
            $cursor = $cursor[$part];
        }
        return $cursor;
    }
}
