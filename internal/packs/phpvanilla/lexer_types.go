package phpvanilla

// TokenKind identifies lexical token categories produced by the pure-Go PHP lexer.
type TokenKind int

const (
	TokInlineHTML TokenKind = iota
	TokOpenTag
	TokOpenTagWithEcho
	TokCloseTag
	TokWhitespace
	TokComment
	TokDocComment
	TokAttribute
	TokConstantString
	TokQuote
	TokEncapsedWhitespace
	TokStartHeredoc
	TokEndHeredoc
	TokCurlyOpen
	TokDollarOpenCurly
	TokBacktick
	TokVariable
	TokNumber
	TokIdent
	TokNameQualified
	TokNameFullyQualified
	TokNameRelative

	// Keywords
	TokDeclare
	TokClass
	TokFinal
	TokReadonly
	TokAbstract
	TokInterface
	TokTrait
	TokEnum
	TokFunction
	TokConst
	TokNew
	TokUse
	TokNamespace
	TokAs
	TokEval
	TokEmpty
	TokEcho
	TokPrint
	TokPrivate
	TokProtected
	TokPublic
	TokStatic

	// Operators and punctuation
	TokObjectOperator
	TokNullsafeObjectOperator
	TokDoubleColon
	TokIsEqual
	TokIsNotEqual
	TokConcatEqual
	TokPunct
)

// Token represents a single PHP lexical token with its 1-based start line.
type Token struct {
	Kind TokenKind
	Text string
	Line int
}

// StringLiteral holds an extracted PHP string literal with interpolation metadata.
type StringLiteral struct {
	Text             string
	Line             int
	HasInterpolation bool
}

// NamespaceRef represents an imported or inline namespace reference in PHP code.
type NamespaceRef struct {
	FQN  string
	Line int
}

var keywordMap = map[string]TokenKind{
	"declare":   TokDeclare,
	"class":     TokClass,
	"final":     TokFinal,
	"readonly":  TokReadonly,
	"abstract":  TokAbstract,
	"interface": TokInterface,
	"trait":     TokTrait,
	"enum":      TokEnum,
	"function":  TokFunction,
	"const":     TokConst,
	"new":       TokNew,
	"use":       TokUse,
	"namespace": TokNamespace,
	"as":        TokAs,
	"eval":      TokEval,
	"empty":     TokEmpty,
	"echo":      TokEcho,
	"print":     TokPrint,
	"private":   TokPrivate,
	"protected": TokProtected,
	"public":    TokPublic,
	"static":    TokStatic,
}

type lexMode int

const (
	modeHTML lexMode = iota
	modePHP
	modeDoubleQuote
	modeHeredoc
)

type lexerFrame struct {
	mode       lexMode
	braceDepth int
	heredocEnd string
}
