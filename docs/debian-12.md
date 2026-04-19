# Como rodar o goASCII no Debian 12

Este guia mostra uma forma simples de rodar o site no Debian 12.

## 1. Instalar dependências

Atualize o sistema e instale os pacotes básicos:

```bash
sudo apt update
sudo apt install -y git curl ca-certificates build-essential
```

## 2. Instalar Go

O projeto usa Go moderno. No Debian 12, prefira usar Go 1.26 ou mais novo.

Verifique sua versão atual:

```bash
go version
```

Se o comando não existir, ou se a versão for antiga demais, instale uma versão atual do Go antes de continuar.

Depois confirme novamente:

```bash
go version
```

## 3. Entrar no projeto

Se você já tiver o projeto na máquina:

```bash
cd /caminho/para/goASCII1/pic2html
```

Se for clonar do seu repositório:

```bash
git clone https://github.com/runawaydevil/goascii.git
cd goascii
```

## 4. Baixar dependências do Go

```bash
go mod download
```

## 5. Testar o projeto

```bash
go test ./...
```

## 6. Gerar o binário

```bash
go build -o goascii
```

Isso vai gerar um executável chamado `goascii`.

## 7. Rodar o site

```bash
./goascii
```

Por padrão, o site sobe em:

```text
http://localhost:8080/
```

Para usar outra porta:

```bash
PORT=3000 ./goascii
```

## 8. Testar no navegador

Abra:

```text
http://localhost:8080/
```

Para renderizar uma imagem externa:

```text
http://localhost:8080/?url=https://exemplo.com/imagem.png
```

## 9. Rodar em segundo plano com systemd

Se quiser deixar o site ativo como serviço no Debian 12, crie um arquivo:

```bash
sudo nano /etc/systemd/system/goascii.service
```

Conteúdo sugerido:

```ini
[Unit]
Description=goASCII web app
After=network.target

[Service]
Type=simple
User=www-data
WorkingDirectory=/caminho/para/goASCII1/pic2html
Environment=PORT=8080
ExecStart=/caminho/para/goASCII1/pic2html/goascii
Restart=always
RestartSec=3

[Install]
WantedBy=multi-user.target
```

Depois rode:

```bash
sudo systemctl daemon-reload
sudo systemctl enable goascii
sudo systemctl start goascii
sudo systemctl status goascii
```

## 10. Ver logs

```bash
sudo journalctl -u goascii -f
```

## Observações

- O projeto serve a imagem demo local da pasta `img`.
- O parâmetro `?url=` aceita imagens públicas via `http` ou `https`.
- O site faz o download da imagem no servidor e aplica validações básicas de segurança.
