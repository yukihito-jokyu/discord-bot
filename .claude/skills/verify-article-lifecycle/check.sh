#!/usr/bin/env bash
# 記事の投稿の流れのモデルを TLC で調べる。
# 使い方: check.sh            Safe.cfg（壊れることが起きない世界）を調べる。通るはず
#         check.sh Crash      Crash.cfg など、名前を指定した cfg を調べる
#         check.sh all        5つの cfg をすべて調べ、それぞれの結果を1行ずつ出す
set -euo pipefail

TLA_VERSION=v1.7.4
TLA_SHA256=936a262061c914694dfd669a543be24573c45d5aa0ff20a8b96b23d01e050e88
JAR="${XDG_CACHE_HOME:-$HOME/.cache}/tla/tla2tools-$TLA_VERSION.jar"
DIR="$(cd "$(dirname "$0")" && pwd)"

if [[ ! -f "$JAR" ]]; then
  mkdir -p "$(dirname "$JAR")"
  curl -fsSL -o "$JAR.tmp" "https://github.com/tlaplus/tlaplus/releases/download/$TLA_VERSION/tla2tools.jar"
  echo "$TLA_SHA256  $JAR.tmp" | shasum -a 256 -c - >/dev/null
  mv "$JAR.tmp" "$JAR"
fi

# run は cfg を1つ調べ、結果を1行目に出す（pass / violated / error）。2行目からは TLC の出力。
# TLC は約束が破れても終了コードが 0 のことがあるので、出力の文言で決める。
run() {
  local work log result
  work="$(mktemp -d)"
  log="$work/tlc.log"
  # TLC は作業用のファイルを今いるところに書くので、使い捨ての場所で動かす。
  (cd "$work" && java -XX:+UseParallelGC -cp "$JAR" tlc2.TLC -workers auto -deadlock -metadir "$work/states" \
    -config "$DIR/$1.cfg" "$DIR/ArticleLifecycle.tla") >"$log" 2>&1 || true

  if grep -q 'is violated' "$log"; then
    result=violated
  elif grep -q 'No error has been found' "$log"; then
    result=pass
  else
    result=error
  fi

  echo "$1: $result"
  cat "$log"
  rm -rf "$work"
  [[ "$result" == pass ]]
}

if [[ "${1:-Safe}" == all ]]; then
  status=0
  for c in Safe Crash StoreFails Ambiguous All; do
    run "$c" | head -1 || status=1
  done
  exit "$status"
fi

run "${1:-Safe}"
