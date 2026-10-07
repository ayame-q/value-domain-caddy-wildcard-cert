# 開発・検証手順

ソースを変更する方や、プラグイン自体の動作を検証する方向けの手順です。通常の導入は[README](../README.md)を参照してください。

## 開発環境を用意する

このリポジトリを取得し、そのディレクトリで作業してください。Go 1.26.6以上が必要です。利用する系列の最新パッチ版を推奨します。依存関係は`go.mod`にあり、現在の構成はCaddy 2.11.7、libdns 1.1.1です。

コードを変更したら、まず実際のDNSへ接続しない模擬APIテストと静的検査を実行してください。

```sh
go test -race ./...
go vet ./...
```

テストでは、既存DNS／TTLの保持、同名TXTの並列追加、片方だけの削除、再実行、応答失敗後の再取得、不完全応答の拒否、キャンセル、エラーへの秘密情報の混入を確認できます。

## Caddyへ組み込んで設定読込を確認する

手元のソースを使ってCaddyをビルドします。この方法は、Dockerを使わずプラグインを組み込みたい場合にも利用できます。

```sh
go install github.com/caddyserver/xcaddy/cmd/xcaddy@v0.4.7
xcaddy build v2.11.7 --with github.com/ayame-q/value-domain-caddy-wildcard-cert=.
./caddy list-modules
```

一覧に`dns.providers.valuedomain`があることを確認してください。Caddyを直接実行する場合は、`VALUE_DOMAIN_API_TOKEN`と`ACME_EMAIL`を実行プロセスの環境変数として渡します。Compose用の`.env`はCaddy単体では読み込みません。

```sh
./caddy validate --config Caddyfile --adapter caddyfile
```

別のトークン変数を指定するなど、設定読込を確認したい場合は、Caddyfileで実行時プレースホルダーを使えます。

```caddyfile
dns valuedomain {env.VALUE_DOMAIN_API_TOKEN}
```

JSON設定でのプロバイダー指定は`{"name":"valuedomain","api_token":"{env.VALUE_DOMAIN_API_TOKEN}"}`です。`validate`の成功は設定読込の確認であり、API権限や証明書発行の成功とは区別してください。

## 実際のDNSとstagingで検証する

自分が管理する検証用ドメインを使い、READMEの設定手順を済ませたうえで、起動前に`.env`を次の値に変更してください。テスト証明書はブラウザから信頼されません。

```dotenv
ACME_CA=https://acme-staging-v02.api.letsencrypt.org/directory
CADDY_DATA_VOLUME=value-domain-caddy-staging
```

```sh
docker compose up -d --build
docker compose logs -f caddy
```

本番稼働中の構成は切り替えず、別の作業ディレクトリ・Composeプロジェクトと未使用ポートで検証してください。同じドメインのDNS更新を本番と同時に行わないでください。

認証用TXTの追加・削除、既存DNSとTTLの保持に加え、証明書の対象名・発行者・有効期間を確認します。

次の例はCaddyを動かしているホストで実行します。`test.example.com`は、検証対象のワイルドカードに含まれるホスト名へ置き換えてください。

```sh
openssl s_client -connect 127.0.0.1:443 -servername test.example.com </dev/null 2>/dev/null |
  openssl x509 -noout -issuer -dates -ext subjectAltName
```

SANに`*.example.com`、issuerにstagingの識別があることを確認してください。再起動後の証明書の保存・再利用と自動更新は、初回発行とは別に確認し、実施した検証と未実施の検証を[検証記録](verification.md)へ残してください。

## 実装を変更するときの確認点

- Caddyへの登録と設定読込は[provider.go](../provider.go)、API通信とDNS変更は[dns.go](../dns.go)で確認できます。モジュール名は`dns.providers.valuedomain`です。
- 公式VDAPI v2の`GET`／`PUT /domains/{domain}/dns`を使い、`libdns.AppendRecords`／`DeleteRecords`を直接実装しています。操作対象は`_acme-challenge`または`_acme-challenge.sub`などの相対名と、認証用のbase64url値です。
- APIはDNS設定の全件置換です。毎回取得した最新状態から対象行だけを変更し、他の行・TTL・`ns_type`を保持してください。要求側のTTLは使わず、返すTXTにもゾーンのTTLを設定します。
- 追加は同じ名前・値の行を重複させず、削除は名前と値が一致する行だけを対象にします。APIが値を二重引用符で囲んで返す場合も、同じ値として照合します。追加済みの値も成功時に返し、Caddyが再試行後に削除できるようにします。削除済みの値の再削除では変更しません。
- ゾーン単位のロックは同じプロセス内の全Providerで共有します。ロック待ちとGET／PUTを含む1操作の上限は30秒です。PUTの結果が不明な場合も古い状態を再送せず、次の操作で取得し直します。
- トークンとAPIレスポンス本文をログやエラーへ含めないでください。証明書の発行・保存・自動更新・DNS反映待ちはCaddyに任せます。

仕様を確認する際は、[Value Domain公式API案内](https://one.value-domain.com/service/api)、[ドメインAPI仕様](https://one.value-domain.com/doc/api/v2/domain)、[アカウントAPI仕様](https://one.value-domain.com/doc/api/v2/account)、[公式TXT書式](https://www.value-domain.com/userguide/faq/101)、[Let's Encrypt staging仕様](https://letsencrypt.org/docs/staging-environment/)を参照してください。個別APIトークンの発行には`POST /account/api-tokens`を使い、既存APIキーまたは`apikey:manage`権限が必要です。

## 検証後に本番へ切り替える場合

検証専用の構成をそのまま本番利用へ移す場合は、`.env`を次の値に戻します。保存領域を分けることで、テスト証明書の再利用を防ぎます。

```dotenv
ACME_CA=https://acme-v02.api.letsencrypt.org/directory
CADDY_DATA_VOLUME=value-domain-caddy-production
```

```sh
docker compose up -d --force-recreate
docker compose logs -f caddy
```

取得後はブラウザでも信頼されることを確認してください。既存の本番構成がある場合は、その証明書ボリューム名を維持してください。
