# 動作環境と権限

## 直接 ICMP の権限

`probe=direct` の ICMP は、外部の `ping` コマンドを使わず、deadman 自身のソケットで送ります。

- **Windows / macOS**: 特権なしで動きます。
- **Linux**: raw ソケット（特権 ICMP）を開ければそれを使います。root で実行するか、実行ファイルに capability を付けてください。

  ```sh
  sudo setcap cap_net_raw+ep ./deadman
  ```

  root でも capability も無い場合は、非特権 ICMP（`SOCK_DGRAM`）を使います。これには、実行するユーザーのグループを `net.ipv4.ping_group_range` で許可しておく必要があります。WSL2 でもこの設定が必要です。

  ```sh
  sudo sysctl -w net.ipv4.ping_group_range="0 2147483647"
  ```

  非特権 LXC コンテナなど、sysctl を変更できない環境では、root か setcap を使ってください。

どちらのソケットも開けない場合は、起動時に画面上部へ警告と対処方法を表示し、直接 ICMP の行は `?` になります。

## 方式ごとの要件

| `probe=` | OS | 権限 | 外部コマンド |
| --- | --- | --- | --- |
| `direct` | すべて | [直接 ICMP の権限](#直接-icmp-の権限) | なし |
| `nexthop` | Linux のみ（ほかの OS では構築エラー） | root か `CAP_NET_RAW`（`ping_group_range` では足りない） | なし |
| `tcp` | すべて | 不要 | なし |
| `tls` | すべて | 不要 | なし |
| `quic` | すべて | 不要 | なし |
| `ssh` | すべて | 不要 | `ssh`（中継先に `ping`） |
| `netns` / `vrf` | Linux のみ（ほかの OS では構築エラー） | root | `ip`、`ping` |
| `routeros` | すべて | 不要 | なし |
| `snmp`（非推奨） | すべて | 不要 | なし |

- 外部コマンドが無い場合、その行は `?` になります。
- `nexthop` の行があり raw ソケットを開けない場合は、起動時に警告と対処方法を表示し、その行は `?` になります。
- ssh の中継先の OS（`os=`）ごとの違いは [ssh](configuration.md#ssh) を参照してください。
- 直接 ICMP の `size=` はすべての OS で使えます。`df=on` は Linux だけで使え、macOS・FreeBSD・Windows などでは構築エラーです。これらの OS では、経路の MTU を超えたという知らせを受け取れず、死活不明でなく損失に数えてしまうためです。
- 直接 ICMP の `source=` にインタフェース名を書いた行は、Windows では構築エラーです。BSD では IPv6 の宛先にだけ使え、FreeBSD ではさらにリンクローカルの宛先に限ります（[direct](configuration.md#direct)）。

## プローブの待ち時間

1 回のプローブは、次の時間で打ち切ります。

| 方式 | 待ち時間 |
| --- | --- |
| `direct` / `nexthop` | 送ってから応答を 1 秒待つ（`timeout=` で変えられる）。`nexthop` では、その前にゲートウェイの MAC アドレスの確認に最大 0.5 秒 |
| `tcp` / `tls` / `quic` | 接続やハンドシェイクが終わるまで 5 秒待つ（`timeout=` で変えられる） |
| `ssh` / `netns` / `vrf` | 実行する ping が応答を 1 秒待ち、コマンド全体を 5 秒で打ち切る。ssh の接続待ちは 3 秒 |
| `ssh`（中継先が Darwin の IPv6） | 15 秒で打ち切る |
| `routeros` / `snmp` | 5 秒 |

`direct`・`nexthop`・`tcp`・`tls`・`quic` でホスト名を監視するときは、これとは別に、名前解決を待ちます。待つ長さは、応答を待つ時間と同じです（1 秒より短ければ 1 秒）。
名前解決やゲートウェイの確認に時間がかかっても、応答を待つ時間は短くなりません。そのぶん 1 回のプローブが長くなり、巡回の間隔が延びることがあります。

ssh の中継先が Darwin の IPv6 は `ping6` で送ります。macOS の `ping6` には応答を待つ時間を指定する方法が無く、応答が無いと約 10 秒待つため、その行のプローブは最大 15 秒かかります。
[`timeout=秒数`](configuration.md#timeout) を書くと、対象ごとに待ち時間を変えられます。書けるのは `direct`・`nexthop`・`tcp`・`tls`・`quic`・`ssh` です。
`ssh` では、コマンド全体の制限を変えます。接続や JUNOS CLI の起動に時間がかかる場合は、この値を増やしてください。SSH の接続待ちは引き続き 3 秒です。
短くするときは、ping の応答待ち（1 秒。Darwin の IPv6 は約 10 秒）に SSH の接続時間を足した値より長くします。それより短いと、対象の無応答が `X` でなく `t` になります。1 秒以下は構築エラーです。
async モードでは、そのプローブが終わるまで次の巡回を始めません。

## Windows の RTT の細かさ

Windows では、`direct`・`tcp`・`tls`・`quic` の RTT は、およそ 0.5〜1 ms の刻みでしか測れません（環境によっては、さらに粗くなります）。
刻みより短い RTT は、0 か、刻み 1 つ分のどちらかになります。同じ LAN の中のホストでは、実際の RTT がほとんど変わらなくても、値が 0 と 0.5 ms の間を行き来して見え、JIT もそのぶん大きく出ることがあります。
応答の有無と損失率は正しく出ます。1 ms より細かい RTT や揺らぎを見たいときは、Linux か macOS で動かしてください。

## 外部コマンドの後始末

外部コマンド（`ssh`・`ip`・`ping`）は、打ち切ったとき、再読み込みや終了で監視を止めたとき、コマンド自身が終わったときに、その子プロセスまで終わらせます。
Unix では専用のプロセスグループ、Windows では Job Object を使います。
ssh の ProxyCommand もこの範囲に含まれます。

## rp_filter

`nexthop` で強制したゲートウェイが、通常の経路と別のインタフェースにある場合の注意です（IPv4 のみ）。
Linux の reverse-path filter が strict（`net.ipv4.conf.*.rp_filter=1`）だと応答が破棄され、到達できるホストが到達できないように見えることがあります。
IPv4 の `nexthop` の行があり、strict なインタフェースがある場合は、起動時に警告します。
`rp_filter` を 2（loose）か 0（off）に設定してください。
