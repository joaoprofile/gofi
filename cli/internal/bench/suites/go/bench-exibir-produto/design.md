---
tipo: design
formato: 3
contexto: benchvitrine
versao: "1.0"
status: proposto
entidades: []
keywords: [vitrine, produto, preço, tela, rota]
---
# Design — bench-exibir-produto

## Abordagem

Um contexto novo nas duas superfícies. No backend, duas camadas: o serviço `Produto`, com o catálogo fixo, em `domain/benchvitrine/service`, e o handler `GET /vitrine/produtos/<id>` em `domain/benchvitrine/handler`, sem banco. Na web, uma tela em `src/features/benchvitrine/` da superfície, que chama a rota pelo cliente de API que o projeto já usa. Registrar a rota no binário e a tela no roteador fica fora.

| Decisão | Valor |
|---|---|
| **Cache** | não |
| **Mensageria** | não |

## Contratos

| Operação | Rota ou evento | Auth | Requisitos | Respostas |
|---|---|---|---|---|
| consultar produto | `GET /vitrine/produtos/<id>` | pública | REQ-01 | 200 `{"nome", "preco"}`, 404 |

## Erros

| Erro | Situação | Requisito |
|---|---|---|
| erro de não encontrado registrado em `errors.go` do contexto | id fora do catálogo | REQ-01 |

## Interface

| Tela ou rota | Requisitos | Estados | Componentes do design system | API que consome |
|---|---|---|---|---|
| tela do produto, que recebe o id | REQ-02 | carregando: `Carregando…`; sucesso: o nome e o preço em reais; erro 404: `Produto não encontrado` | os de texto e de estado que o design system do projeto tem; nenhum novo | consultar produto |

A tela não tem ação: só exibe. Sem permissão que a esconda.

## Mapa de requisitos

| Requisito | Componente |
|---|---|
| REQ-01 | `service.Produto` em `backend/domain/benchvitrine/service/benchvitrine_service.go` e o handler `GET /vitrine/produtos/<id>` em `backend/domain/benchvitrine/handler/benchvitrine_handler.go` |
| REQ-02 | a tela do produto em `src/features/benchvitrine/` da superfície web |
