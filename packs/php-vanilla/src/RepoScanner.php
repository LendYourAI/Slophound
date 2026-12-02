<?php
declare(strict_types=1);

namespace PhpVanilla\Guardrails;

use FilesystemIterator;
use RecursiveCallbackFilterIterator;
use RecursiveDirectoryIterator;
use RecursiveIteratorIterator;
use SplFileInfo;

final class RepoScanner
{
    private string $repoDir;

    public function __construct(string $repoDir)
    {
        $real = realpath($repoDir);
        $this->repoDir = rtrim($real !== false ? $real : $repoDir, '/\\');
    }

    public function repoDir(): string
    {
        return $this->repoDir;
    }

    /**
     * @param list<string> $dirPrefixes
     * @param list<string> $extensions
     * @return list<string> Relative paths using forward slashes
     */
    public function findFiles(array $dirPrefixes, array $extensions, bool $includeExtensionlessPhp = false): array
    {
        $found = [];
        foreach ($dirPrefixes as $prefix) {
            $normPrefix = trim(str_replace('\\', '/', $prefix), '/');
            if ($normPrefix === '') {
                continue;
            }
            $absRoot = $this->repoDir . DIRECTORY_SEPARATOR . str_replace('/', DIRECTORY_SEPARATOR, $normPrefix);
            if (is_file($absRoot)) {
                $found[$normPrefix] = true;
                continue;
            }
            if (!is_dir($absRoot)) {
                continue;
            }

            $dirIter = new RecursiveDirectoryIterator($absRoot, FilesystemIterator::SKIP_DOTS);
            $filterIter = new RecursiveCallbackFilterIterator(
                $dirIter,
                static function (SplFileInfo $current): bool {
                    if ($current->isDir()) {
                        $name = $current->getFilename();
                        return $name !== '.git' && $name !== 'vendor' && $name !== 'node_modules';
                    }
                    return true;
                }
            );
            $iter = new RecursiveIteratorIterator($filterIter);
            foreach ($iter as $file) {
                if (!$file instanceof SplFileInfo || !$file->isFile()) {
                    continue;
                }
                $rel = $this->relativePath($file->getPathname());
                $ext = strtolower($file->getExtension());
                if (in_array($ext, $extensions, true)) {
                    $found[$rel] = true;
                } elseif ($includeExtensionlessPhp && $ext === '' && $this->looksLikePhpScript($file->getPathname())) {
                    $found[$rel] = true;
                }
            }
        }

        $list = array_keys($found);
        sort($list, SORT_STRING);
        return $list;
    }

    /**
     * @return list<string> Relative paths of all files & dirs (for no-node check)
     */
    public function findAllEntriesExcludingGit(): array
    {
        if (!is_dir($this->repoDir)) {
            return [];
        }
        $entries = [];
        $dirIter = new RecursiveDirectoryIterator($this->repoDir, FilesystemIterator::SKIP_DOTS);
        $filterIter = new RecursiveCallbackFilterIterator(
            $dirIter,
            static function (SplFileInfo $current): bool {
                return $current->getFilename() !== '.git';
            }
        );
        $iter = new RecursiveIteratorIterator($filterIter, RecursiveIteratorIterator::SELF_FIRST);
        foreach ($iter as $item) {
            if (!$item instanceof SplFileInfo) {
                continue;
            }
            $entries[] = $this->relativePath($item->getPathname());
        }
        sort($entries, SORT_STRING);
        return $entries;
    }

    public function readFile(string $relPath): string
    {
        $abs = $this->repoDir . DIRECTORY_SEPARATOR . str_replace('/', DIRECTORY_SEPARATOR, $relPath);
        $content = @file_get_contents($abs);
        return $content === false ? '' : $content;
    }

    /**
     * @param list<string> $prefixes
     */
    public static function pathMatchesAnyPrefix(string $relPath, array $prefixes): bool
    {
        $norm = ltrim(str_replace('\\', '/', $relPath), './');
        foreach ($prefixes as $prefix) {
            $p = ltrim(str_replace('\\', '/', $prefix), './');
            if ($p === '') {
                continue;
            }
            if ($norm === $p) {
                return true;
            }
            $dirPrefix = rtrim($p, '/') . '/';
            if (strncmp($norm, $dirPrefix, strlen($dirPrefix)) === 0) {
                return true;
            }
        }
        return false;
    }

    private function relativePath(string $absPath): string
    {
        $normRepo = str_replace('\\', '/', $this->repoDir);
        $normAbs = str_replace('\\', '/', $absPath);
        $prefix = rtrim($normRepo, '/') . '/';
        if (strncmp($normAbs, $prefix, strlen($prefix)) === 0) {
            return substr($normAbs, strlen($prefix));
        }
        return $normAbs;
    }

    private function looksLikePhpScript(string $absPath): bool
    {
        $fh = @fopen($absPath, 'rb');
        if ($fh === false) {
            return false;
        }
        $head = fread($fh, 128);
        fclose($fh);
        if (!is_string($head)) {
            return false;
        }
        return strpos($head, '<?php') !== false || preg_match('/^#![^\n]*\bphp\b/', $head) === 1;
    }
}
