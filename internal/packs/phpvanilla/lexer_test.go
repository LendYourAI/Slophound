package phpvanilla

import (
	"reflect"
	"strings"
	"testing"
)

func TestLexerCommentsStringsAndInterpolation(t *testing.T) {
	src := `<?php
declare(strict_types=1);
// class FakeClass {} $_GET['x']
# hash comment eval($x)
/* block
   comment time() */
/** doc comment SELECT * FROM users */
#[Override]
final readonly class Demo {
    public string $a = 'class NotClass {}';
    public string $b = "SELECT * FROM {$table} WHERE id = ${id} AND name = $name";
    public string $c = <<<SQL
SELECT id FROM {$tbl} WHERE a = :a
SQL;
    public string $d = <<<'NOW'
SELECT * FROM {$notInterpolated}
NOW;
}
`
	tokens := Tokenize(src)

	// Verify no TokClass inside comments/strings; only the real class Demo.
	classCount := 0
	for _, tok := range tokens {
		if tok.Kind == TokClass {
			classCount++
			if tok.Line != 9 {
				t.Fatalf("unexpected TokClass on line %d", tok.Line)
			}
		}
		if tok.Kind == TokEval {
			t.Fatalf("unexpected TokEval from comment: %+v", tok)
		}
		if tok.Kind == TokVariable && tok.Text == "$_GET" {
			t.Fatalf("unexpected $_GET variable from comment: %+v", tok)
		}
	}
	if classCount != 1 {
		t.Fatalf("expected exactly 1 TokClass, got %d", classCount)
	}

	lits := ExtractStringLiterals(tokens)
	if len(lits) != 4 {
		t.Fatalf("expected 4 string literals, got %d: %+v", len(lits), lits)
	}
	if lits[0].HasInterpolation || lits[0].Text != "class NotClass {}" {
		t.Fatalf("unexpected single-quoted literal: %+v", lits[0])
	}
	if !lits[1].HasInterpolation || !strings.Contains(lits[1].Text, " __VAR__ ") {
		t.Fatalf("expected interpolated placeholder in double-quoted literal: %+v", lits[1])
	}
	if !lits[2].HasInterpolation || !strings.Contains(lits[2].Text, " __VAR__ ") {
		t.Fatalf("expected interpolated placeholder in heredoc literal: %+v", lits[2])
	}
	if lits[3].HasInterpolation {
		t.Fatalf("nowdoc must not mark HasInterpolation=true: %+v", lits[3])
	}
}

func TestLexerNamespaceExtraction(t *testing.T) {
	src := `<?php
namespace App\Modules\Billing\Domain;
use App\Modules\Auth\Domain\Contracts\TokenVerifier;
use App\Modules\Auth\{Domain\Contracts\A as AliasA, Domain\Contracts\B};
use function App\Kernel\helpers\escape;
// use App\Modules\Fake\IgnoreMe;
final class Handler {
    public function run(\PDO $pdo): void {
        $fn = function () use ($pdo) {};
        $x = \App\Modules\Ledger\Domain\Contracts\Port::class;
    }
}
`
	refs := ExtractNamespaceReferences(Tokenize(src))
	var fqns []string
	for _, r := range refs {
		fqns = append(fqns, r.FQN)
	}
	want := []string{
		`App\Modules\Auth\Domain\Contracts\TokenVerifier`,
		`App\Modules\Auth\Domain\Contracts\A`,
		`App\Modules\Auth\Domain\Contracts\B`,
		`App\Kernel\helpers\escape`,
		`PDO`,
		`App\Modules\Ledger\Domain\Contracts\Port`,
	}
	if !reflect.DeepEqual(fqns, want) {
		t.Fatalf("ExtractNamespaceReferences = %v, want %v", fqns, want)
	}
}

func TestLexerBraceDepthWithDollarCurly(t *testing.T) {
	src := `<?php
$x = "${y}";
$z = "{$a['k']}";
`
	tokens := Tokenize(src)
	opens := 0
	closes := 0
	for _, tok := range tokens {
		if tok.Text == "{" || tok.Kind == TokCurlyOpen || tok.Kind == TokDollarOpenCurly {
			opens++
		}
		if tok.Text == "}" {
			closes++
		}
	}
	if opens != closes || opens != 2 {
		t.Fatalf("mismatched brace count opens=%d closes=%d", opens, closes)
	}
}
