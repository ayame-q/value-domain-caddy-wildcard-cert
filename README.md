# value-domain-caddy-wildcard-cert

Value DomainのDNSを使って、CaddyでサブドメインをHTTPS公開するためのプラグインです。ワイルドカード証明書の取得・更新に必要なDNS認証を自動化します。

付属のDocker Compose設定を使えば、Goのインストールは不要です。ここでは、`https://app.example.com` へのアクセスを、既存のWebサービス `http://192.168.1.10:3000` へ転送します。

## 用意するもの

- Value Domainの公式DNS（`valuedomain1`／`valuedomain11`）を使うドメイン。他社DNS、GMO／eNom DNS、無料ネームサーバーの別サービスは対象外です。
- 対象ドメインのDNSを読み書きできるVDAPI v2のAPIトークン。[Value DomainのAPI案内](https://one.value-domain.com/service/api)を参照してください。権限を指定する場合は、`example.com|dns:read` と `example.com|dns:write` が必要です。
- GitとDocker Composeが使えるサーバー、およびCaddyから接続できる転送先のWebサービス。

公開する名前（例：`app.example.com`）のAレコードをCaddyサーバーの公開IPv4アドレスへ向け、TCP 80／443を接続可能にしてください。ルーター配下ならポート転送も必要です。AAAAレコードを設定する場合はIPv6でも到達できるようにします。サーバーからはValue Domain・Let's EncryptへのHTTPS通信とDNS問い合わせが必要です。

## 1. ダウンロードしてトークンを設定する

```sh
git clone https://github.com/ayame-q/value-domain-caddy-wildcard-cert.git
cd value-domain-caddy-wildcard-cert
cp .env.example .env
chmod 600 .env
```

`.env`の次の2項目を入力します。残りの項目はそのままで使えます。

```dotenv
VALUE_DOMAIN_API_TOKEN=取得したAPIトークン
ACME_EMAIL=自分のメールアドレス
```

継続利用できる手動発行のAPIトークンを使用します（OAuthトークンの自動更新には非対応）。トークンは`.env`だけに保存し、共有しないでください。期限や接続元IP制限を設定している場合は、継続して利用できることも確認してください。

## 2. ドメインと転送先を設定する

付属の[Caddyfile](Caddyfile)を編集します。変更するのは、`*.example.com`、`app.example.com`、`192.168.1.10:3000`の3か所です。

```caddyfile
{
	admin off
	persist_config off
}

*.example.com {
	tls {
		issuer acme {
			dir {$ACME_CA:https://acme-v02.api.letsencrypt.org/directory}
			email {$ACME_EMAIL}
			dns valuedomain
			disable_http_challenge
			disable_tlsalpn_challenge
			propagation_delay 2m
			propagation_timeout 10m
		}
	}
	@app host app.example.com
	handle @app {
		reverse_proxy 192.168.1.10:3000
	}
	handle {
		respond "Not Found" 404
	}
}
```

転送先には、**Caddyコンテナから接続できるアドレス**を指定します。`localhost`や`127.0.0.1`はCaddyコンテナ自身を指すため、ホストや別のサーバーへ転送するときは使いません。同じDockerネットワーク内なら `app:3000` のようにサービス名を指定できます。

この設定では、`app.example.com`だけを転送し、ほかの1階層のサブドメインには404を返します。`*.example.com`の証明書は、`example.com`自体や`a.b.example.com`には使えません。

## 3. 起動する

```sh
docker compose up -d --build
docker compose logs -f caddy
```

初回はビルドと証明書の取得に数分かかります。取得後、ブラウザで `https://app.example.com` を開き、転送先の画面が表示されれば完了です。ログの表示は `Ctrl+C` で終了できます（Caddyは動き続けます）。

サンプルはLet's Encryptの本番証明書を取得します。Caddyを稼働させておけば、以後の証明書更新も自動で行われます。

## サブドメインを追加する

DNSに新しい名前のA／AAAAレコードを設定し、Caddyfileの最後の `handle`（404を返す部分）の前に追加します。

```caddyfile
@blog host blog.example.com
handle @blog {
	reverse_proxy 192.168.1.20:8080
}
```

Caddyfileや`.env`を変更したら、次のコマンドで反映します。コンテナの再作成中は短い停止が発生します。

```sh
docker compose up -d --force-recreate
```

## 運用時の注意

- **証明書を保存したボリュームを維持する**：通常の停止は `docker compose down` を使います。`down -v`は証明書と秘密鍵も削除するため使わないでください。`/data`のボリュームを安全にバックアップしてください。
- **同じドメインのDNS更新を同時に行わない**：証明書の取得・更新中に別のCaddyや管理画面からDNS設定を変更すると、変更が上書きされる可能性があります。
- **接続できない場合はログを確認する**：`docker compose logs --tail=100 caddy`でエラーを確認します。証明書取得の失敗はAPIトークンの権限・期限・IP制限、`502`は転送先のアドレス・ポート・到達性を確認してください。

以前のStaging用サンプルを使っている場合、既存の`.env`は自動では変わりません。[本番への切り替え手順](docs/development.md#検証後に本番へ切り替える場合)を参照してください。すでに本番運用中なら現在の証明書ボリューム名を維持します。

## 関連ドキュメント

- [開発・検証手順](docs/development.md)：ローカルビルド、テスト、Let's Encrypt Stagingでの検証
- [検証記録](docs/verification.md)：実施済みの検証と未検証項目
- [MIT License](LICENSE)
