# Yalnızca stdio konuşan MCP istemcileri

Panelin MCP uç noktası `https://<panel adresi>/mcp` adresidir (streamable HTTP). İstemcilerin
çoğu panelde oluşturulan bir token ile ona doğrudan bağlanır. Yalnızca yerel bir program başlatıp
onunla stdin ve stdout üzerinden konuşabilen bir istemci için `zerostack mcp` küçük bir köprüdür:
her mesajı olduğu gibi uç noktaya gönderir ve yanıtları geri yazar. Yetkisi tam olarak token'ın
yetkisidir; araç eklemez, sunucuda hiçbir şey açmaz.

## Gerekenler

- Panelde oluşturulmuş bir token; yalnızca sizin okuyabildiğiniz bir dosyada:

  ```sh
  mkdir -p ~/.config/zerostack && chmod 700 ~/.config/zerostack
  printf '%s\n' '<token>' > ~/.config/zerostack/mcp-token && chmod 600 ~/.config/zerostack/mcp-token
  ```

- İstemcinin çalıştığı makinede `zerostack` programı. Sürümde Linux için vardır
  (`zerostack_linux_amd64`, `zerostack_linux_arm64`). Başka sistemlerde imajı Docker ile çalıştırın
  (aşağıda).

## Bağlanma

```sh
zerostack mcp --url https://panel.example.com/mcp --token-file ~/.config/zerostack/mcp-token
```

Aynı komutu istemcide stdio sunucusu olarak ekleyin, örneğin Claude Code'da:

```sh
claude mcp add zerostack -- zerostack mcp --url https://panel.example.com/mcp --token-file ~/.config/zerostack/mcp-token
```

Docker ile token dosya yerine ortam değişkeninden gelir:

```sh
docker run -i --rm -e ZEROSTACK_MCP_TOKEN ghcr.io/badursun/zerostack:latest mcp --url https://panel.example.com/mcp
```

`--url` yerine `ZEROSTACK_MCP_URL` de kullanılabilir. Token komut satırında hiçbir zaman kabul
edilmez; orada makinenin diğer kullanıcıları görebilir.

## Köprünün reddettikleri

- `localhost` dışında düz `http://` adresler.
- Yönlendirmeler: token yalnızca verilen adrese gönderilir. Panelin son adresini kullanın.
- 32 MB'tan büyük mesajlar.

## Sık görülen hatalar

- *the panel refused the token (401)* — token yanlış, süresi dolmuş ya da iptal edilmiş. Panelde
  yeni bir token oluşturun; köprü durur, böylece istemci hatayı gösterir.
- *the panel limits how often MCP is called* — belirtilen süre kadar bekleyip yeniden deneyin.
- *can be read by other users* — token dosyasını başkaları okuyabiliyor; `chmod 600` yapın.
