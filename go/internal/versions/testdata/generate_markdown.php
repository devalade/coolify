<?php

// Generates markdown.json with the changelog HTML the PHP app produces for the
// constructs changelog entries use. It renders with League CommonMark (the
// engine behind spatie/laravel-markdown) and applies the styling pass of
// App\Services\ChangelogService verbatim.
//
// HEADING_ANCHORS=1 additionally renders with the app's MarkdownRenderer, to
// show the presentation-only difference (anchor links, Shiki highlighting).
//
// Usage: php generate_markdown.php > ../testdata/markdown.json

require '/Users/macuser/Works/opensource/coollabsio/coolify/vendor/autoload.php';

use League\CommonMark\Environment\Environment;
use League\CommonMark\Extension\CommonMark\CommonMarkCoreExtension;
use League\CommonMark\MarkdownConverter;

$environment = new Environment([]);
$environment->addExtension(new CommonMarkCoreExtension());
$markdown = new MarkdownConverter($environment);

function applyCustomStyling(string $html): string
{
    $html = preg_replace('/<h1[^>]*>/', '<h1 class="text-xl font-bold dark:text-white mb-2">', $html);
    $html = preg_replace('/<h2[^>]*>/', '<h2 class="text-lg font-semibold dark:text-white mb-2">', $html);
    $html = preg_replace('/<h3[^>]*>/', '<h3 class="text-md font-semibold dark:text-white mb-1">', $html);
    $html = preg_replace('/<p[^>]*>/', '<p class="mb-2 dark:text-neutral-300">', $html);
    $html = preg_replace('/<ul[^>]*>/', '<ul class="mb-2 ml-4 list-disc">', $html);
    $html = preg_replace('/<ol[^>]*>/', '<ol class="mb-2 ml-4 list-decimal">', $html);
    $html = preg_replace('/<li[^>]*>/', '<li class="dark:text-neutral-300">', $html);
    $html = preg_replace('/<pre[^>]*>/', '<pre class="bg-gray-100 dark:bg-coolgray-300 p-2 rounded text-sm overflow-x-auto my-2">', $html);
    $html = preg_replace('/<code[^>]*>/', '<code class="bg-gray-100 dark:bg-coolgray-300 px-1 py-0.5 rounded text-sm">', $html);
    $html = preg_replace('/<a([^>]*)>/', '<a$1 class="text-blue-500 hover:text-blue-600 underline" target="_blank" rel="noopener">', $html);
    $html = preg_replace('/(?<!href="|href=\')(?<!src="|src=\')(?<!>)(?<!\/)(https?:\/\/[^\s<>"]+)(?![^<]*<\/a>)/', '<a href="$1" class="text-blue-500 hover:text-blue-600 underline" target="_blank" rel="noopener">$1</a>', $html);

    return preg_replace('/<strong[^>]*>/', '<strong class="font-semibold dark:text-white">',
        preg_replace('/<em[^>]*>/', '<em class="italic dark:text-neutral-300">', $html));
}

$samples = [
    'heading one' => "# Release notes\n",
    'heading two' => "## Release notes\n",
    'heading three' => "### Release notes\n",
    'heading four' => "#### Fixes\n",
    'paragraph' => "A plain paragraph.\n",
    'paragraph with inline formatting' => "A paragraph with **bold**, *italic* and `code`.\n",
    'two paragraphs' => "First paragraph.\n\nSecond paragraph.\n",
    'soft line break' => "First line\nsecond line\n",
    'unordered list' => "- one\n- two\n- three\n",
    'ordered list' => "1. one\n2. two\n",
    'list with formatting' => "- **New:** a thing\n- `--flag` support\n",
    'fenced code' => "```\nphp artisan up\n```\n",
    'markdown link' => "See [the docs](https://coolify.io/docs) now.\n",
    'plain url' => "Visit https://coolify.io/docs now.\n",
    'plain url with query' => "Open https://example.test/?a=1&b=2 today.\n",
    'link followed by plain url' => "[Docs](https://coolify.io/docs) and https://example.test\n",
    'html characters' => "Use a < b & c > d, said \"the user\".\n",
    'heading with code' => "## Use `laravel new`\n",
    'unicode text' => "Améliorations et correctifs, côté serveur — prêt.\n",
    'brackets without a link' => "[important] read [the docs](https://coolify.io/docs) first.\n",
    'mixed document' => "## Added\n\n- A new **Dashboard** widget\n- Faster builds, see [docs](https://coolify.io/docs)\n\n```\ncomposer update\n```\n\nThanks to everyone at https://coolify.io.\n",
    'empty' => "",
];

$cases = [];
foreach ($samples as $name => $source) {
    $cases[] = [
        'name' => $name,
        'markdown' => $source,
        'html' => applyCustomStyling($markdown->convert($source)->getContent()),
    ];
}

echo json_encode($cases, JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES), "\n";
