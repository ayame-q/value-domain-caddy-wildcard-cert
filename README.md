# value-domain-caddy-wildcard-cert

Value Domainの公式DNSを使っているドメインで、Let's Encryptのワイルドカード証明書を取得するためのCaddyプラグインです。認証用のTXTレコードを自動で追加・削除し、証明書の保存と自動更新はCaddyが行います。

たとえば`*.example.com`の証明書で、`www.example.com`や`app.example.com`をHTTPSで公開できます。

> 実際のValue Domain APIとLet's Encryptのstaging・本番で、ワイルドカード証明書の発行、TXTの削除、既存DNSとTTLの保持を確認済みです。再起動後の証明書再利用も確認しました。更新時期を迎えた際の自動更新は未検証です。[検証記録](docs/verification.md)を確認し、まずテスト証明書で動作を確かめてください。

## はじめる前に

このREADMEでは、付属のDocker Compose設定を使って、テスト証明書の取得から本番利用まで進めます。プラグインを組み込んだCaddyはDocker内でビルドするため、手元にGoをインストールする必要はありません。

次のものを用意してください。

- **Value Domainで管理しているドメインと公式DNS**：対応するDNSタイプは`valuedomain1`／`valuedomain11`です。GMO／eNom DNS、他社DNS、無料ネームサーバーの別サービス（`/freedns`）は対象外です。
- **DNSを読み書きできるAPIトークン**：準備方法は次の節で説明します。
- **GitとDocker Composeを使える実行環境**：Value Domain・Let's EncryptへのHTTPS通信と、DNS問い合わせが必要です。

証明書の認証はDNSで行うため、認証のために外部へ80／443ポートを開ける必要はありません。Webサイトも公開する場合は、利用するホスト名のA／AAAAレコードとポートを別途設定してください。付属のCompose設定は80／443ポートを使用します。

## 1. APIトークンを準備する

Value Domainのコントロールパネルへログインし、API KEY管理からVDAPI v2で使えるキーを準備してください。権限付きの個別トークンは、[公式アカウントAPI](https://one.value-domain.com/doc/api/v2/account)からも発行できます。

継続して自動更新できるよう、手動発行のAPIトークンを使用します。権限を指定できる場合は、対象ドメインのDNS読み取り・書き込みだけに限定してください。`example.com`の場合は次の2つです。

- `example.com|dns:read`
- `example.com|dns:write`

トークンの有効期限と失効条件も確認してください。期限がある場合は、切れる前に差し替えが必要です。OAuthアクセストークンの自動更新には対応していません。接続元IP制限を設定している場合は、Caddyを動かすホストの外向きIPを許可してください。

## 2. ファイルを取得して設定する

```sh
git clone https://github.com/ayame-q/value-domain-caddy-wildcard-cert.git
cd value-domain-caddy-wildcard-cert
cp .env.example .env
chmod 600 .env
```

まず、エディターで`.env`の次の2項目を入力してください。

| 項目 | 入力する内容 |
| --- | --- |
| `VALUE_DOMAIN_API_TOKEN` | 準備したAPIトークン |
| `ACME_EMAIL` | 証明書取得に使う連絡先メールアドレス |

`ACME_CA`と`CADDY_DATA_VOLUME`は、最初はサンプルのままにします。テスト用の発行先と保存領域が選ばれています。`.env`はGit管理から除外されています。トークンをREADME・Caddyfile・共有するログへ書き込まないでください。

次に、[Caddyfile](Caddyfile)のこの行を、自分のドメインへ置き換えてください。

```caddyfile
*.example.com, example.com {
```

`*.example.com`は1階層のサブドメイン用です。`example.com`自体もHTTPSで使う場合は、カンマの後ろのドメインも残してください。

付属の設定は、`dns valuedomain`でこのプラグインを選び、Let's Encryptを発行元に指定しています。トークンは環境変数から読み込むため、Caddyfileへ入力する必要はありません。設定全体は[Caddyfile](Caddyfile)、ビルドと保存領域の構成は[Dockerfile](Dockerfile)と[compose.yaml](compose.yaml)で確認できます。

## 3. テスト証明書を取得する

最初はLet's Encryptの**staging（テスト環境）**で、認証が成功することを確認します。サンプルではTXT追加後に2分待ってからDNS反映を確認します。取得完了まで数分待ってください。

```sh
docker compose build
docker compose run --rm --no-deps caddy caddy validate --config /etc/caddy/Caddyfile --adapter caddyfile
docker compose up -d
docker compose logs -f caddy
```

`validate`が成功したら設定の読み込みは完了です。続いてログで証明書の取得成功を確認し、Value DomainのDNS設定画面で次の点を確認してください。

- 認証に使ったTXT値が削除されていること。
- 元からあるDNSレコード・同名の別TXT値・TTLが維持されていること。

stagingの証明書はブラウザで信頼されないため、HTTPSでアクセスすると証明書の警告が出ます。これはテスト用証明書の性質です。本番へ進む前に、ログで取得が成功していることを確認してください。

## 4. 本番の証明書へ切り替える

テスト証明書の取得とDNSの後片付けを確認できたら、`.env`の次の2行を変更してください。

```dotenv
ACME_CA=https://acme-v02.api.letsencrypt.org/directory
CADDY_DATA_VOLUME=value-domain-caddy-production
```

設定を反映し、本番証明書の取得をログで確認します。

```sh
docker compose up -d --force-recreate
docker compose logs -f caddy
```

Webサイトを公開する場合は、Caddyfile末尾の`respond "HTTPS is ready"`を、用途に合った配信設定へ置き換えてください。

## 自動更新と日常の運用

Caddyを継続稼働させ、APIトークン・DNS通信・保存領域を維持すると、Caddyが証明書を自動更新します。証明書更新用のcronを追加する必要はありません。

**証明書の保存領域を残してください。** 付属のCompose設定では、証明書・秘密鍵・ACMEアカウントを`/data`の名前付きボリュームに保存します。stagingと本番は別のボリュームです。`/config`も永続化しています。通常の停止では`docker compose down`を使い、保存領域も削除する`docker compose down -v`は使わないでください。`/data`は秘密鍵を含むため、安全にバックアップしてください。

**トークンを差し替えたら、コンテナを作り直してください。** `.env`を編集して`docker compose up -d --force-recreate`を実行すると、新しい値が読み込まれます。環境変数はホストやDockerの管理者から参照できるため、`.env`と管理権限を保護してください。実値を含む`docker compose config`の出力は共有しないでください。

**同じドメインのDNS更新は、1つのCaddyプロセスに集約してください。** 発行・更新中に別のCaddy、DNS更新ツール、管理画面から同じDNS設定を変更すると、変更が上書きされる可能性があります。プラグイン内では並行更新を調整しますが、別プロセスや管理画面との競合は防げません。

取得に失敗した場合は、`docker compose logs caddy`を確認し、トークンの権限・期限・接続元IP制限、対応DNSの利用、外向き通信を確認してください。タイムアウト時はDNS側に変更が適用されている場合があるため、DNS設定画面で認証用TXTの状態も確認してください。

## プラグインを開発・検証する方へ

ここからは、ソースを変更する方や、プラグイン自体の動作を検証する方向けの手順です。

### 開発環境を用意する

このリポジトリを取得し、そのディレクトリで作業してください。Go 1.26.6以上が必要です。利用する系列の最新パッチ版を推奨します。依存関係は`go.mod`にあり、現在の構成はCaddy 2.11.7、libdns 1.1.1です。

コードを変更したら、まず実際のDNSへ接続しない模擬APIテストと静的検査を実行してください。

```sh
go test -race ./...
go vet ./...
```

テストでは、既存DNS／TTLの保持、同名TXTの並列追加、片方だけの削除、再実行、応答失敗後の再取得、不完全応答の拒否、キャンセル、エラーへの秘密情報の混入を確認できます。

### Caddyへ組み込んで設定読込を確認する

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

### 実際のDNSとstagingで検証する

前半の手順で、自分が管理するドメインのテスト証明書を取得してください。認証用TXTの追加・削除、既存DNSとTTLの保持に加え、証明書の対象名・発行者・有効期間を確認します。

次の例はCaddyを動かしているホストで実行します。`test.example.com`は、検証対象のワイルドカードに含まれるホスト名へ置き換えてください。

```sh
openssl s_client -connect 127.0.0.1:443 -servername test.example.com </dev/null 2>/dev/null |
  openssl x509 -noout -issuer -dates -ext subjectAltName
```

SANに`*.example.com`、issuerにstagingの識別があることを確認してください。再起動後の証明書の保存・再利用と自動更新は、初回発行とは別に確認し、実施した検証と未実施の検証を[検証記録](docs/verification.md)へ残してください。

### 実装を変更するときの確認点

- Caddyへの登録と設定読込は[provider.go](provider.go)、API通信とDNS変更は[dns.go](dns.go)で確認できます。モジュール名は`dns.providers.valuedomain`です。
- 公式VDAPI v2の`GET`／`PUT /domains/{domain}/dns`を使い、`libdns.AppendRecords`／`DeleteRecords`を直接実装しています。操作対象は`_acme-challenge`または`_acme-challenge.sub`などの相対名と、認証用のbase64url値です。
- APIはDNS設定の全件置換です。毎回取得した最新状態から対象行だけを変更し、他の行・TTL・`ns_type`を保持してください。要求側のTTLは使わず、返すTXTにもゾーンのTTLを設定します。
- 追加は同じ名前・値の行を重複させず、削除は名前と値が一致する行だけを対象にします。APIが値を二重引用符で囲んで返す場合も、同じ値として照合します。追加済みの値も成功時に返し、Caddyが再試行後に削除できるようにします。削除済みの値の再削除では変更しません。
- ゾーン単位のロックは同じプロセス内の全Providerで共有します。ロック待ちとGET／PUTを含む1操作の上限は30秒です。PUTの結果が不明な場合も古い状態を再送せず、次の操作で取得し直します。
- トークンとAPIレスポンス本文をログやエラーへ含めないでください。証明書の発行・保存・自動更新・DNS反映待ちはCaddyに任せます。

仕様を確認する際は、[Value Domain公式API案内](https://one.value-domain.com/service/api)、[ドメインAPI仕様](https://one.value-domain.com/doc/api/v2/domain)、[アカウントAPI仕様](https://one.value-domain.com/doc/api/v2/account)、[公式TXT書式](https://www.value-domain.com/userguide/faq/101)、[Let's Encrypt staging仕様](https://letsencrypt.org/docs/staging-environment/)を参照してください。個別APIトークンの発行には`POST /account/api-tokens`を使い、既存APIキーまたは`apikey:manage`権限が必要です。

## ライセンス

[MIT License](LICENSE)
