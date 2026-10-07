# value-domain-caddy-wildcard-cert

Value Domain公式DNSと**VDAPI v2**を使い、CaddyでLet's Encryptのワイルドカード証明書を取得・自動更新する小さなGoプラグインです。MITライセンス。

プロバイダー名は`valuedomain`、Caddyモジュール名は`dns.providers.valuedomain`です。`libdns.AppendRecords`／`DeleteRecords`を直接実装し、`_acme-challenge`または`_acme-challenge.sub`などの相対名に対する認証用TXTだけを操作します。証明書の発行・保存・更新とDNS反映待ちはCaddyが担当します。

## 前提とAPIの範囲

- [公式API案内](https://one.value-domain.com/service/api)で推奨されるv2を採用。`https://api-one.value-domain.com/v2/domains/{domain}/dns`のGET／PUTを使用します。[ドメインAPI仕様](https://one.value-domain.com/doc/api/v2/domain)
- ドメインがValue Domainの管理対象で、公式DNSの`ns_type`が`valuedomain1`または`valuedomain11`であること。GMO／eNom DNS、他社DNS、別APIの`/freedns`は対象外です。ネームサーバーはこのプラグインでは変更しません。
- v2で有効なBearer APIトークンを用意します。無人運転用には手動発行のAPIトークンを使い、可能なら`example.com|dns:read`と`example.com|dns:write`のみに限定します。`expires_at`と失効条件を確認し、期限がある場合は更新前に差し替えてください。短命なOAuthアクセストークンのrefreshは実装していません。[アカウントAPI仕様](https://one.value-domain.com/doc/api/v2/account)
- 実行環境からValue Domain／Let's EncryptへHTTPS通信と、DNS問い合わせができること。DNS-01の認証自体には外部から80／443ポートへの到達は不要です。Web公開時は利用するホストのA／AAAAとポートを別途用意します。

## 最短手順：Docker Composeでstaging検証

1. Value Domainのコントロールパネルへログインし、API KEY管理でキーを準備します。権限付きの個別トークンは[公式アカウントAPI](https://one.value-domain.com/doc/api/v2/account)の`POST /account/api-tokens`でも発行できます（既存APIキーまたは`apikey:manage`権限が必要）。`dns:read`／`dns:write`を付与し、APIの接続元IP制限がある場合は実行ホストの外向きIPを許可します。キーやパスワードをチャット・Gitへ貼らないでください。
2. ソースを取得し、認証情報をGit管理外の`.env`へ配置します。

   ```sh
   git clone https://github.com/ayame-q/value-domain-caddy-wildcard-cert.git
   cd value-domain-caddy-wildcard-cert
   cp .env.example .env
   chmod 600 .env
   ```

   エディターで`.env`の`VALUE_DOMAIN_API_TOKEN`と`ACME_EMAIL`を実値に変更します。`Caddyfile`の`example.com`を所有ドメインへ置き換えます。`*.example.com`は1階層のサブドメイン用で、ルートドメインも必要ならサンプルの`example.com`を残します。
3. 設定を確認して起動します。

   ```sh
   docker compose build
   docker compose run --rm --no-deps caddy caddy validate --config /etc/caddy/Caddyfile --adapter caddyfile
   docker compose up -d
   docker compose logs -f caddy
   ```

   `validate`は設定読込の確認のみで、API権限・DNS反映・証明書発行の確認ではありません。初期値は**Let's Encrypt staging**です。ログで証明書取得成功を確認し、DNS管理画面で既存レコード・TTLが維持され、認証用の対象値だけが削除されたことを確認します。既存の同名TXTがあれば、それも残っていることを確認してください。

   TLS応答とSAN・issuerの確認例（`test.example.com`を実際のホストへ変更）:

   ```sh
   openssl s_client -connect 127.0.0.1:443 -servername test.example.com </dev/null 2>/dev/null |
     openssl x509 -noout -issuer -dates -ext subjectAltName
   ```

   SANに`*.example.com`、issuerにstagingの識別があることを確認します。staging証明書はブラウザで信頼されません。[Let's Encrypt staging仕様](https://letsencrypt.org/docs/staging-environment/)

## 本番へ切り替える

stagingの発行・TXT削除・既存DNS保持を確認した後、`.env`の次の2行を変更します。

```dotenv
ACME_CA=https://acme-v02.api.letsencrypt.org/directory
CADDY_DATA_VOLUME=value-domain-caddy-production
```

```sh
docker compose up -d --force-recreate
docker compose logs -f caddy
```

`issuer acme`でLet's Encryptを明示指定しています。証明書・秘密鍵・ACMEアカウントは`/data`の名前付きボリュームへ永続化し、stagingと本番で分けます。`/config`も永続化します。**`docker compose down -v`は保存領域を削除するため通常運用では使わないでください。** `/data`は秘密鍵を含むため、安全にバックアップします。Caddyを継続稼働させ、APIトークン・DNS通信・保存領域を維持すればCaddyが自動更新します。

## xcaddy／Caddyfile

Go 1.26.6以上の修正版、Caddy 2.11.7、libdns 1.1.1を使用します。Goは利用する系列の最新パッチ版を推奨します。手元のソースからビルドできます（公開後は`=.`を外してタグを指定できます）。

```sh
go install github.com/caddyserver/xcaddy/cmd/xcaddy@v0.4.7
xcaddy build v2.11.7 --with github.com/ayame-q/value-domain-caddy-wildcard-cert=.
./caddy list-modules | rg '^dns.providers.valuedomain$'
```

`VALUE_DOMAIN_API_TOKEN`を環境変数で渡し、サンプルの`Caddyfile`を使用してください。省略時にその環境変数を読みます。明示する場合も設定には実値を埋めず、Caddyの実行時プレースホルダーを使えます。

```caddyfile
dns valuedomain {env.VALUE_DOMAIN_API_TOKEN}
```

JSON設定は`{"name":"valuedomain","api_token":"{env.VALUE_DOMAIN_API_TOKEN}"}`です。トークンを変更したらCaddyを再起動して読み直します。プラグインは認証情報・APIレスポンス本文をログへ出しません。環境変数はホスト／Docker管理者から参照できるため、`.env`・管理権限を保護し、実値を含む`docker compose config`出力の共有を避けてください。

## DNS保持と競合の限界

- 毎回GETした最新の全レコードへTXTの行を追加／削除し、そのままPUTします。未変更の行（他のTXT、A／MX等、コメント、空白、未知の行）と既存ゾーンTTL・`ns_type`を保持します。要求側TTLは採用せず、返すTXTにもゾーンTTLを使います。[公式TXT書式](https://www.value-domain.com/userguide/faq/101)
- 同名に異なるTXT値を追加でき、削除は**名前と値が一致する行だけ**が対象です。改行・空白・引用符を含む値は拒否し、認証用のbase64url値に限定します。任意TXTの管理や引用・エスケープの推測変換は行いません。
- 同じ追加の再実行は重複行を作りません。既にある値も成功時に返すため、Caddyが曖昧な通信失敗後に再試行しても後片付けできます。削除済みの値の再削除は何も変更しません。同一入力内の重複もDNSには1値だけを保持します。
- 同じプロセス内の全Providerで、正規化したゾーン名ごとの排他制御を共有します。ロック待ちとGET／PUTを含む1操作に30秒の上限があり、呼び出し元のキャンセルにも従います。
- 公式仕様に条件付き更新／revisionの記載がない全件置換APIのため、**別プロセス・別ホスト・管理画面・他のDNS更新ツールとの同時更新は防げません**。同じゾーンを更新するCaddyは1プロセスに集約し、発行／更新中の管理画面や他ツールによる編集を避けてください。タイムアウト等ではサーバー側の適用結果が不明な場合があり、古いPUTの自動再送や復元はせず、次回もGETから行います。失敗時はDNSの状態と対象TXTを確認してください。

## 開発・検証状況

```sh
go test -race ./...
go vet ./...
```

模擬APIテストは既存DNS／TTL保持、同名TXTの並列追加、値単位の削除、再実行、応答失敗後の再取得、不完全応答の拒否、キャンセル、認証情報の非表示を確認します。

実行結果と未実施の項目は[検証記録](docs/verification.md)に記載します。実APIとLet's Encrypt stagingは認証情報を準備してから実証する必要があり、模擬APIや`validate`の成功だけでは発行・自動更新の成功を保証しません。
