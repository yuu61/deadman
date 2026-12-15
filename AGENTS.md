# AGENTS.md

deadman は ping によるホスト死活監視 TUI（Go）。使い方・設定の構文・CLI フラグ・権限要件は README.md と
docs/ にあり、ここでは繰り返さない。このファイルには、コードやリンターからは見えず、知らずに触ると壊れる
約束と不変条件だけを書く。

## 作業の約束

- 完了と判断する前とコミットする前に `make check`（go.mod・整形・lint・vet・test）を通す。他の目的は `make help`。
- リントの指摘は `//nolint`・`// #nosec` で抑止せず、構造で直す。抑止は理由を付けた本当の例外だけにし、
  同じルールの抑止が増えるなら `.golangci.yml` を調整する。
- `.golangci.yml` で無効にしてよいのは、golangci-lint が非推奨にした旧版と、理由を書いた例外だけ。
  リンター全体を外す前に、`exclusions.rules`（path・text）や設定で範囲を狭める。
- エラーを `_ =` や `x, _ :=` で捨てない（errcheck の `check-blank` が拾う）。読み取り専用の資源とソケットの
  `Close` は `errcheck.exclude-functions` に入れてあり、書き込んだファイルの `Close` は結果を返す。
  prober の best-effort な呼び出しは `discard(...)` で明示する（他のパッケージには置いていない）。
- OS 別の対になったファイル（`*_linux.go` と `*_other.go`、`unix` と `!unix` など）は両方を直す。
  `make check` の vet と lint は、開発機に加えて他の OS と 32bit（`CROSS_PLATFORMS`）でも回る。
  `manual` タグのテストも対象で、`golangci-lint run` 単体は開発機の OS 向けのファイルしか見ない。
- コミットメッセージは Conventional Commits（type は英語、件名と本文は日本語）。

## 利用者との契約

- 設定の文法、CLI フラグ、ログのファイル名（行の同一性から作る）は、利用者の設定やスクリプトが依存する契約。
  後方互換のためのシムは置かないが、変えるときは意図して変え、同じ変更で README と docs を直し、
  コミットに `BREAKING CHANGE:` を書く。
- 内部の表現（型・パッケージ・関数）は、外から見える振る舞いを変えない限り自由に作り替えてよい。

## 不変条件

- **依存は内側へ**: domain ← application ← infrastructure / presentation。組み立ては `cmd/deadman` だけが行う。
  外側の機能が要るなら内側にポートを宣言し、外側で実装する。層ごとの禁止 import は depguard が検査する。
- **監視状態の持ち主は 1 つ**: 統計と履歴を変えるのは、Bubble Tea の Update ゴルーチン上で呼ぶ
  `monitoring.Session` の `Update` と `ResetStatistics` だけ。プローブや設定の読み直しは Task（別ゴルーチン）で
  走り、結果をイベントで返すだけで、生きている統計を読み書きしない。ロックが無いのはこの前提による。読み手には
  切り離したコピーを渡す。
- **世代**: リロードは新しい世代を作り、古い世代のタイマー・結果・遅れたリロード完了は `Session` が捨てる。
  この照合を迂回する経路を作らない。アダプタが持つ資源は、世代の終了か未適用リロードの破棄で、
  UI が完了を受け取らなくても一度だけ解放する。
- **失敗は値**: プローブは `error` でなく `probe.Result` のコードで結果を返す。対象の無応答だけを損失に数え、
  中継の失敗や観測できなかった結果は死活不明として統計に加えない。
- **確定は Compile の 1 か所**: 設定の綴りを型に変えるのは configfile、既定値・値域・監視経路の規則は
  `probe.Compile`、実行はアダプタ。I/O なしで判定できる誤りはすべて Compile で拒否し、構築後に毎ラウンド
  失敗する行を作らない。アダプタは Plan を検査・分類し直さない（例外は argv に置く値の先頭 `-` の拒否と、
  この OS で送れない方式の拒否。どちらも構築エラーにする）。OS によらない前者は `prober.Check` に置き、
  `New` と `--check` が同じ判定を使う。OS による後者は `unsendableOn` の 1 か所に置き、`New` だけが使う
  （設定は監視元と別のホストで検査されることがある）。
- **行の同一性**: 行の ID は `probe.Plan.Identity()`（方式・宛先・その方式で意味を持つ条件）と出現順から作り、
  リロードでの履歴の引き継ぎとログのファイル名に使う。表示名・資格情報・既定値を書いたかどうかでは変わらない。
  出現順は構築できた行だけで数える（構築エラーの行は Identity を持たない）。
  Identity を変えるとログのファイル名が変わる（契約の変更）。
- **種類は閉じた型で**: 層をまたぐ「種類」は `//sumtype:decl` の閉じた型で表し、番兵（`-1`・nil・空文字）で
  種類や省略を表さない。型 switch を `any` に落として gochecksumtype の網羅検査から外さない。

## 落とし穴

- 端末への問い合わせ（背景色など）は Bubble Tea のコマンド（`tea.RequestBackgroundColor` など）で出し、
  応答はメッセージで受ける。stdin/stdout で直接問い合わせると、応答がキー入力として読まれうる。
  `lipgloss.HasDarkBackground` と `charm.land/lipgloss/v2/compat`（import しただけで問い合わせる）は使わない。
- 画面の色は `tui` の `look` が端末の色数と背景ごとにパレットから選ぶ。24 ビットの色をそのまま描くと
  レンダラが近い色へ変換し、パレットのコントラストの保証が崩れる。
- 表示幅: 結果バーのグリフは 1 セル。East Asian Ambiguous 幅の文字（`×`・`²`・`│` など）をレイアウトに使わない。
  SGR を含む文字列の幅は `lipgloss.Width` で測る。
