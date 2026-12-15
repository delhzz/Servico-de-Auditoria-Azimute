// Package schema embute o CQL do Cassandra no binário. Assim o serviço cria o
// keyspace e as tabelas sozinho ao subir (CREATE ... IF NOT EXISTS), sem passo
// manual no cqlsh. O mesmo arquivo continua servindo ao cassandra-init do
// docker-compose local.
package schema

import _ "embed" // o "_" importa só pelo efeito: habilita a diretiva go:embed

//go:embed cassandra.cql
var Cassandra string
