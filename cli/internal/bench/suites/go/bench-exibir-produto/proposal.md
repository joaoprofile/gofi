---
tipo: mudanca
formato: 3
contextos: [benchvitrine]
versao: "1.0"
status: proposto
depende_de: []
superficies: [backend, web]
keywords: [vitrine, produto, preço, tela, rota]
---
# Mudança — bench-exibir-produto

## Por quê

A pessoa precisa ver, numa tela, o nome e o preço de um produto da vitrine; a tela lê os dois de uma rota da API.

## O que muda

- benchvitrine: REQ-01 novo (consulta HTTP do produto); REQ-02 novo (tela do produto)

## Impacto

Contexto novo, sem dependentes: o serviço e o handler do pacote `domain/benchvitrine`, sem banco, e uma tela na superfície web que consome a rota.

## Fora desta mudança

- Registrar a rota no binário e subir o servidor — fica para a mudança do bootstrap HTTP.
- Registrar a tela no roteador da aplicação e o link para ela — fica para a mudança da navegação.
