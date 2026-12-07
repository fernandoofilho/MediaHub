# MediaHub

Servidor de imagens com painel em Go, metadados no SQLite e entrega pública pelo filesystem. No Docker, o Nginx entrega os arquivos. Fora dele, o próprio processo serve `/i/`.

## Instalar e provisionar

```sh
./install
```

O comando compila o binário se a origem estiver mais nova e abre o provisionamento no terminal. Ele pede usuário e senha. Enter na senha gera uma senha aleatória. Usuário, senha e a primeira API key aparecem uma vez.

```sh
./bin/mediahub reset-password
./bin/mediahub rotate-key
```

Subir o servidor local:

```sh
./bin/mediahub serve
./bin/mediahub serve -p 9000
./bin/mediahub serve -p 8080 -m
```

Flags do `serve` (também funcionam sem escrever `serve`, por exemplo `./bin/mediahub -p 9000`):

- `-p` — porta TCP; sobrescreve `MEDIAHUB_ADDR` (equivale a escutar em `:<porta>`)
- `-m` — sobe em segundo plano, imprime o PID e devolve o terminal (útil em VPS; em produção, prefira systemd)

O painel fica em `http://127.0.0.1:8080/login`. Depois de entrar, use **Pastas** para publicar o que terá link público e **API Keys** para gerenciar integrações. **Perfil** e **Segurança** ficam no ícone de conta no topo.

## Upload

```sh
curl -F "file=@foto.jpg" -F "folder=campanha" -H "X-API-Key: mh_..." http://127.0.0.1:8080/api/v1/images
```

Também aceita `Authorization: Bearer`. A resposta traz `id`, `url`, `hash`, `mime`, `size`, `width`, `height` e `deduplicated`.

## Nginx na VPS

Com o binário escutando em localhost (ex.: `./bin/mediahub serve -p 8181`), use o modelo em `deploy/nginx-vps.conf`: proxy para o app, entrega estática de `/i/` e TLS com Let's Encrypt. Defina `MEDIAHUB_TRUST_PROXY=1` no processo (veja `deploy/mediahub.service`).

Com **Cloudflare** no DNS, use modo SSL **Full (strict)** na zona e o certificado de origem do Let's Encrypt no Nginx (ou um Origin Certificate da Cloudflare).

## Docker

```sh
docker compose build
docker compose run --rm -it app provision
docker compose up -d
```

## Variáveis

Preferência para `MEDIAHUB_*`. `STATICBOX_*` ainda funciona como legado.

- `MEDIAHUB_ADDR` — escuta do processo Go, padrão `:8080` (a flag `-p` tem prioridade)
- `MEDIAHUB_DATA` — diretório de `mediahub.db` e `images/`, padrão `data`
- `MEDIAHUB_PUBLIC_BASE` — se definida, substitui a URL gravada no provisionamento
- `MEDIAHUB_SERVE_FILES` — `1` entrega `/i/` pelo Go; no Docker fica `0`
- `MEDIAHUB_TRUST_PROXY` — usa o último endereço de `X-Forwarded-For`
- `MEDIAHUB_UPLOAD_MAX` — limite em bytes, padrão 20971520
- `MEDIAHUB_UPLOAD_RATE` — envios por minuto e por IP, padrão 30
- `MEDIAHUB_SECURE_COOKIE` — `1` ou `0`; sem valor, segue o esquema da URL pública