#!/bin/bash
# Recursos que a aplicação espera encontrar na AWS, criados a cada subida da
# LocalStack. Troque os exemplos pelos do seu projeto; para aplicar:
#   docker compose -f docker-compose.aws.yml restart localstack
# Se um comando falhar, a LocalStack fica "unhealthy": veja
#   docker logs service-localstack
set -euo pipefail

# SQS: o SDK não cria filas.
awslocal sqs create-queue --queue-name orders
awslocal sqs create-queue --queue-name orders-dlq

# S3
awslocal s3 mb s3://gofi-local

# Secrets Manager
awslocal secretsmanager create-secret --name gofi/local --secret-string '{"example":"value"}'
