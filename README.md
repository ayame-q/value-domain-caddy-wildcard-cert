# value-domain-caddy-wildcard-cert

Value DomainのDNSでDNS-01認証を行うCaddyプラグインです。
ワイルドカード証明書の取得・更新はCaddyが管理します。

## 必要条件

- Value Domainの公式DNS（`valuedomain1`／`valuedomain11`）を利用しているドメイン
- 対象ドメインの `dns:read`／`dns:write` 権限を持つ[VDAPI v2トークン](https://one.value-domain.com/service/api)（OAuthトークンの自動更新には非対応）
- Docker Compose

## 使い方

```sh
git clone https://github.com/ayame-q/value-domain-caddy-wildcard-cert.git
cd value-domain-caddy-wildcard-cert
cp .env.example .env
chmod 600 .env
```

`.env`にAPIトークンとメールアドレスを設定します。ほかの項目は既定値でLet's Encryptの本番環境を使用します。

```dotenv
VALUE_DOMAIN_API_TOKEN=your-api-token
ACME_EMAIL=you@example.com
```

[Caddyfile](Caddyfile)のドメインと転送先を変更します。
付属の設定例は `*.example.com` の証明書を取得し、次のルーティングで `https://app.example.com` を `http://127.0.0.1:3000` へ転送します。

```caddyfile
# *.example.com ブロック内
@app host app.example.com
handle @app {
	reverse_proxy 127.0.0.1:3000
}
handle {
	respond "Not Found" 404
}
```

変更箇所は `*.example.com`、`app.example.com`、`127.0.0.1:3000` の3か所です。サブドメインを追加する場合は、最後の `handle` の前にホスト別の `handle` を追加します。

公開名のDNSと80／443への到達性、Caddyコンテナから転送先への接続を整え、起動します。

```sh
docker compose up -d --build
docker compose logs -f caddy
```

初回の証明書取得には数分かかります。取得後、`https://app.example.com` でアクセスできます。

Caddyfile・環境変数の変更はコンテナ再作成で反映します（短時間の停止あり）。

```sh
docker compose up -d --force-recreate
```

## 注意点

- 証明書を保存する `/data` のボリュームを維持してください。
- DNS更新APIは全件置換です。同じドメインに対し、複数のCaddyプロセスや別ツールから同時にDNSを更新しないでください。

## 開発・検証ドキュメント

- [開発・Staging検証手順](docs/development.md)
- [検証記録](docs/verification.md)

## ライセンス
[MIT License](LICENSE)
