<?php
declare(strict_types=1);

return [
    'paths' => [
        'php' => ['src', 'bin', 'tests'],
        'source' => ['src', 'bin', 'tools'],
        'templates' => ['ui'],
        'migrations' => ['database/migrations'],
        'css' => ['public/assets/css'],
        'js' => ['public/assets/js'],
        'html' => ['ui', 'public'],
        'bin' => ['bin'],
    ],
    'tokensCssPath' => 'public/assets/css/tokens.css',
    'namespaces' => [
        'root' => 'App\\',
        'kernel' => 'App\\Kernel\\',
        'modules' => 'App\\Modules\\',
    ],
    'kernelDir' => 'src/Kernel',
    'modulesDir' => 'src/Modules',
    'dataDirs' => ['Data', 'src/Kernel/Database'],
    'databaseDir' => 'src/Kernel/Database',
    'domainSubdir' => 'Domain',
    'contractsSubdir' => 'Domain/Contracts',
    'dependsOn' => [
        'Billing' => ['Auth'],
        'Auth' => [],
    ],
    'moduleAllowedKernelImports' => [
        'App\\Kernel\\',
    ],
    'owners' => [
        'httpRequest' => ['src/Kernel/Http/'],
        'env' => ['src/Kernel/Config/Env.php'],
        'clock' => ['src/Kernel/Clock/'],
        'processAllowlist' => ['tools/Git/GitRunner.php'],
        'rawOutputAllowlist' => ['ui/copy.php'],
        'policyExemptionDirs' => [],
    ],
    'policy' => [
        'actorClass' => 'Actor',
        'handlerSuffixes' => ['Handler', 'UseCase'],
        'serviceSuffixes' => ['Service'],
        'mutatingMethodPrefixes' => [
            'create',
            'update',
            'delete',
            'save',
            'store',
            'revoke',
            'grant',
            'assign',
            'release',
            'submit',
            'approve',
            'reject',
            'cancel',
        ],
    ],
    'finalClass' => [
        'abstractExceptionBases' => [
            'ProblemException',
            'DomainException',
            'RuntimeException',
            'LogicException',
        ],
    ],
    'templates' => [
        'allowedEchoHelpers' => ['e', 'url', 'asset', 'component', 'slot', 'asset_tags'],
    ],
    'css' => [
        'allowedLayers' => ['tokens', 'reset', 'base', 'layout', 'components', 'utilities'],
        'allowedBreakpoints' => ['30rem', '48rem', '64rem', '80rem'],
        'allowedKeywords' => [
            '0',
            '100%',
            'auto',
            'none',
            'inherit',
            'initial',
            'unset',
            'currentColor',
            'transparent',
        ],
    ],
    'allowedExternalHosts' => [
        'https://avatars.githubusercontent.com',
    ],
    'migration' => [
        'filenamePattern' => '/^\d{14}_[a-z0-9_]+\.sql$/',
        'requireTimeouts' => true,
        'noTransactionMarker' => '-- migrate:no-transaction',
    ],
];
