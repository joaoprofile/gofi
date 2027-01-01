# Ambiente local

Os containers de que a aplicação precisa para rodar na sua máquina, em dois
modos. Rode os comandos dentro desta pasta. É preciso ter Docker com Compose v2.

| Modo | Comando | O que sobe |
|---|---|---|
| Infra local | `docker compose up -d` | Postgres, Redis, Kafka, observabilidade e SonarQube |
| AWS local | `docker compose -f docker-compose.aws.yml up -d` | LocalStack, Postgres e Redis |
| AWS + observabilidade | `docker compose -f docker-compose.aws.yml --profile obs up -d` | + OpenTelemetry, Loki, Tempo, Prometheus e Grafana |
| AWS + Kafka | `docker compose -f docker-compose.aws.yml --profile kafka up -d` | + Kafka e Kafka UI |
| AWS completo | `docker compose -f docker-compose.aws.yml --profile obs --profile kafka up -d` | tudo acima |

Use **infra local** quando a aplicação não depende da AWS e **AWS local** quando
ela usa SQS, S3, Secrets Manager ou outro serviço da AWS.

Para subir só alguns serviços, diga os nomes: `docker compose up -d postgres redis`.

## Ligar a aplicação

O `.env` na raiz do projeto já vem pronto para a infra local. Para a AWS local,
acrescente as variáveis dela ao fim do arquivo, a partir da raiz do projeto:

```sh
cat ops/localstack/.env-aws-example >> .env
```

Quando uma variável se repete no `.env`, vale a última. Para voltar à infra
local, apague o bloco acrescentado.

O SDK do gofi não precisa de mudança no código: `AWS_ENDPOINT_URL` e
`BUCKET_ENDPOINT` apontam para a LocalStack. Na AWS de verdade, não as defina.

## Parâmetros

Defina no terminal ou em um arquivo `.env` **nesta pasta**, que é diferente do
`.env` da aplicação.

| Variável | Padrão | Para quê |
|---|---|---|
| `COMPOSE_FILE` | `docker-compose.yml` | `docker-compose.aws.yml` torna a AWS local o modo padrão |
| `COMPOSE_PROFILES` | vazio | perfis sempre ligados, como `obs,kafka` |
| `KAFKA_TOPICS` | `orders:8 orders-dlq:4` | tópicos criados na subida, como `nome:partições` |
| `AWS_REGION` | `sa-east-1` | região em que os recursos são criados; use a mesma na aplicação |
| `LOCALSTACK_IMAGE` | `localstack/localstack:4.14.0` | outra versão da LocalStack |
| `LOCALSTACK_AUTH_TOKEN` | vazio | token, exigido pelas versões depois da 4.14.0 |

Com este `.env`, um simples `docker compose up -d` sobe a AWS local completa:

```sh
COMPOSE_FILE=docker-compose.aws.yml
COMPOSE_PROFILES=obs,kafka
```

## Endereços e senhas

| Serviço | Endereço | Acesso |
|---|---|---|
| LocalStack | http://localhost:4566 | qualquer credencial |
| Postgres | `localhost:5432` | `postgres` / `102030`, banco `postgres`, sem SSL |
| Redis | `localhost:6379` | senha `102030` |
| Kafka | `localhost:9092` | sem senha |
| Kafka UI | http://localhost:9002 | sem senha |
| Grafana | http://localhost:3000 | `admin` / `admin` |
| OpenTelemetry (OTLP) | `localhost:4317` (gRPC), `localhost:4318` (HTTP) | sem senha |
| Prometheus | http://localhost:9091 | sem senha |
| MinIO (dados de Loki e Tempo) | http://localhost:9001 | `lokiuser` / `lokipassword` |
| SonarQube (só na infra local) | http://localhost:9003 | `admin` / `admin` |

O Grafana já vem ligado a Prometheus, Loki e Tempo.

## Serviços AWS

**Recursos do projeto:** filas, buckets e segredos são criados pelo
`aws-init.sh`. Troque os exemplos pelos do seu projeto e aplique:

```sh
docker compose -f docker-compose.aws.yml restart localstack
```

A LocalStack não guarda dados: cada reinício começa do zero e roda o script de
novo. Postgres, Redis e Kafka não são afetados.

**Consultar ou testar um serviço:** use o `awslocal`, que é a AWS CLI apontada
para a LocalStack.

```sh
docker exec service-localstack awslocal sqs list-queues
docker exec service-localstack awslocal s3 ls s3://gofi-local
```

**O que funciona:** S3, SQS, SNS, DynamoDB, Lambda, EventBridge, Kinesis, Step
Functions, Secrets Manager, SSM, IAM, KMS, CloudWatch, API Gateway e outros. A
lista completa está em http://localhost:4566/_localstack/health.

**O que não funciona nesta versão:** RDS, ElastiCache e MSK, que aqui são os
containers de Postgres, Redis e Kafka. Cognito, ECS e ECR não têm substituto.

**Lambda:** as funções rodam em containers que a LocalStack cria, e por isso ela
tem acesso ao Docker da máquina. Se não usa Lambda, apague a linha do
`docker.sock` no `docker-compose.aws.yml`.

## No dia a dia

Na AWS local, acrescente `-f docker-compose.aws.yml --profile '*'` depois de
`docker compose`, para incluir os serviços dos perfis.

| Para | Comando |
|---|---|
| Ver o estado | `docker compose ps` |
| Ver os logs | `docker compose logs -f kafka` |
| Parar, mantendo os dados | `docker compose stop` |
| Remover os containers, mantendo os dados | `docker compose down` |
| Apagar também os dados | `docker compose down -v` |

## Se algo der errado

- **`port is already allocated`:** outro programa ou projeto usa a porta. Pare-o
  ou troque o número da esquerda em `ports`.
- **Mais de um projeto gofi na máquina:** os containers e os dados têm os mesmos
  nomes em todos, então os projetos compartilham um único ambiente. Um
  `docker compose down` aqui remove também o que outro projeto está usando, e o
  `down -v` apaga os dados de todos.
- **LocalStack `unhealthy`:** um comando do `aws-init.sh` falhou. Veja qual em
  `docker logs service-localstack`.
- **A aplicação não acha a fila ou o bucket:** confira se o nome está no
  `aws-init.sh` e se a região é a mesma nos dois lados.
