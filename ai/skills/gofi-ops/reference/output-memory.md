# Memória e output ao concluir

## Atualização de memória ao concluir

> **Como gravar:** `gofi memory write {contexto}` com o arquivo inteiro pela entrada
> padrão — não `Edit`/`Write`. O Claude Code trata `.claude/` como sensível e pede
> aprovação a cada edição ali; numa fase conduzida ninguém aprova, e a memória não
> fecha. O comando confere o frontmatter (`contexto`, `versao`, `status`, `keywords`)
> antes de gravar. Protocolo: `.claude/expertise/harness-protocols/memory.md`.

Aplicar as três:

### 1. `.claude/memory/contexts/{contexto-infra}.md`

(`{contexto-infra}` = nome do contexto de plataforma/infra, ex.: `infra`,
`platform`.)

Pós-baseline v1.0, **não** apende entrada datada. Ao concluir:
1. **Refresh do `## Estado atual`** — recursos provisionados, ambientes cobertos, coexistência legado↔novo e decisões entram como as-built vigente.
2. Atualize `atualizado` no frontmatter (o plan `N add/change/destroy` entra no `## Estado atual`). O `## Histórico de versões` só ganha linha quando a mudança fecha (arquivada).

Protocolo em `.claude/expertise/harness-protocols/memory.md`.

### 2. `.claude/memory/contexts/{contexto-infra}.md` — frontmatter

```yaml
status: {estágio corrente}
atualizado: {data}
```

> O índice global é gerado por `/gofi-status`. **`project.md` só é tocado**
> se nasceu um **serviço/binário novo** (tabela "Serviços").

### 3. A mudança de infra e a spec viva — não se editam

Ambas são seladas (decisão 0003). O que a entrega revela vai para a memória
do contexto de infra:

- **Topologia** — recursos e outputs reais quando diferirem do previsto, no
  `## Estado atual`.
- **Migração** — o estado do corte legado→novo (o que coexiste, o que já saiu),
  no `## Estado atual`.
- Divergir do design da mudança (região, sizing, topologia) é decisão: pare e
  pergunte.

---

## Output esperado

```
### Arquivos criados
- {ops.path}/iac/global/{...}.tf
- {ops.path}/iac/modules/{capability}/{main,variables,outputs}.tf
- {ops.path}/iac/envs/dev/{main.tf,backend.tf,dev.tfvars}
- {ops.path}/deploy/base/{service}.yaml
- {ops.path}/deploy/overlays/dev/{...}
- {ops.path}/ci/{build,test,scan}.sh
- {ops.path}/pipelines/{pipeline do provedor}.yml
- {ops.path}/README.md                              (topologia PlantUML)

### Plan (dev)
- Add: {N recursos}  Change: {N}  Destroy: {N}
- Stateful afetado: {nenhum | lista — exige aprovação}

### Coexistência com o legado
- Permanece: {mecanismo vigente intacto}
- Migra: {o que o novo passa a cobrir}
- Corte pendente: {condição declarada na spec}

### Decisões
- [ADR inline quando relevante]

### Próximos passos
- Revisar o plan e aprovar `apply` em dev
- Configurar secrets no secret store (nada versionado)
- Validar deploy em dev antes de promover staging/prod
```
