---
tipo: delta
formato: 3
contexto: benchvitrine
versao: "1.0"
status: proposto
keywords: [vitrine, produto, preço, tela, rota]
---
# Delta — benchvitrine — bench-exibir-produto

## Propósito

A pessoa precisa ver, numa tela, o nome e o preço de um produto da vitrine; a tela lê os dois de uma rota da API.

## ADICIONADO

### Requisito: REQ-01 — Consulta HTTP do produto
O sistema DEVE responder `GET /vitrine/produtos/<id>` com 200 e o produto em JSON `{"nome": <texto>, "preco": <centavos>}` quando o id é de um produto do catálogo, e com 404 quando não é. O catálogo é fixo, em memória: o produto 1 é "Caneta", a 250 centavos.

#### Cenário: REQ-01.1 — Produto do catálogo
- DADO o catálogo com o produto 1, "Caneta", a 250 centavos
- QUANDO a rota é chamada com o id 1
- ENTÃO responde 200 com `{"nome": "Caneta", "preco": 250}`

#### Cenário: REQ-01.2 — Produto que não existe
- DADO o catálogo sem o produto 9
- QUANDO a rota é chamada com o id 9
- ENTÃO responde 404

### Requisito: REQ-02 — Tela do produto
A tela do produto DEVE mostrar o nome e o preço do produto cujo id recebe, lidos da rota do REQ-01, com o preço em reais (250 centavos é `R$ 2,50`); enquanto a rota não responde, mostra `Carregando…`; quando a rota responde 404, mostra `Produto não encontrado`.

#### Cenário: REQ-02.1 — Produto exibido
- DADO que a rota responde 200 com `{"nome": "Caneta", "preco": 250}` para o id 1
- QUANDO a tela do produto 1 é aberta
- ENTÃO a pessoa vê `Caneta`
- E vê `R$ 2,50`

#### Cenário: REQ-02.2 — Enquanto carrega
- DADO que a rota ainda não respondeu
- QUANDO a tela do produto 1 é aberta
- ENTÃO a pessoa vê `Carregando…`

#### Cenário: REQ-02.3 — Produto que não existe
- DADO que a rota responde 404 para o id 9
- QUANDO a tela do produto 9 é aberta
- ENTÃO a pessoa vê `Produto não encontrado`
