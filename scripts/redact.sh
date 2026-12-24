read -r -d '' REDACT_PERL <<'PERL' || true
BEGIN { $lit = $ENV{REDACT_LITERAL} // ''; }
my $cookie = qr/observebase_(?:session|login|cli_login|connect)/i;
my $key = qr/(?!\w*tokens["']?\s*[:=]\s*\d+(?![\w.~+\/=-]))\w*(?:password|passwd|token|secret|api[_-]?key|private[_-]?key|access[_-]?key)\w*/i;
s{(://)[^/\s:\@]+:[^/\s\@]+\@}{${1}\[redacted]\@}g;
s/\b(ob[abciklprstw]|pub)_[A-Za-z0-9_-]+/${1}_\[redacted]/gi;
s/(Bearer\s+)[A-Za-z0-9._~+\/=-]+/${1}\[redacted]/gi;
s/\b((?:authorization|cookie|set-cookie|x-api-key|$cookie)["']?\s*[:=]\s*)(?:(["'])(?:(?:\\.|(?!\2)[^\\])*\2|(?:(?!\2).)*\2)|.*)/defined $2 ? "${1}${2}\[redacted]${2}" : "${1}\[redacted]"/gie;
s/($cookie\s+)\S+/${1}\[redacted]/gi;
s/(--password)[ =]\S+/${1} \[redacted]/gi;
s/($key)(["']?\s*[:=]\s*)(["'])(?:(?:\\.|(?!\3)[^\\])*\3|(?:(?!\3).)*\3)/${1}${2}${3}\[redacted]${3}/g;
s/($key)(["']?\s*[:=]\s*)(?!\[redacted\])[^\s,;&"'}\])]+/${1}${2}\[redacted]/g;
s/([?&]code=)[^&\s#"']+/${1}\[redacted]/gi;
s/\Q$lit\E/\[redacted]/g if length $lit;
PERL

redact() {
  perl -pe "$REDACT_PERL"
}
