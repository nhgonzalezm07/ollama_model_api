# ollama_model_api

# 🚀 API Text-to-SQL con Go, Ollama & PostgreSQL

API backend desarrollada en **Go (Golang)** que implementa un agente **Text-to-SQL**. Permite convertir preguntas de negocio en lenguaje natural a consultas SQL dinámicas ejecutables sobre una base de datos **PostgreSQL**, utilizando **Ollama Function Calling** y garantizando filtros de seguridad.

---

## 🎯 Objetivo del Proyecto

El objetivo principal de esta solución es ofrecer una interfaz de consulta automatizada donde los usuarios o clientes puedan realizar preguntas en lenguaje natural sobre sus datos de negocio (por ejemplo, pedidos, ventas e ingresos) sin requerir conocimientos en SQL.

### Características Clave:
- **Traducción Inteligente:** Usa un Modelo de Lenguaje de Gran Escala (LLM) alojado en Ollama mediante herramientas (*Function Calling / Tools*).
- **Seguridad e Integridad:** Bloquea comandos peligrosos (`DROP`, `DELETE`, `UPDATE`, `INSERT`, etc.) asegurando únicamente la ejecución de consultas de lectura (`SELECT` / `WITH`).
- **Resguardo de Datos Sensibles:** Instruye al modelo para omitir datos sensibles (como IDs internos de clientes) y limitar los registros retornados (máximo 100).
- **Mapeo Dinámico de Resultados:** Escanea filas y columnas dinámicamente sin importar la estructura de los campos retornados por el `SELECT`.

---

## 🛠️ Tecnologías y Librerías Utilizadas

### Librerías Externas (Go Modules)

| Librería / Módulo | Descripción / Propósito |
| :--- | :--- |
| **`github.com/jackc/pgx/v5/pgxpool`** | Driver y controlador de pool de conexiones concurrente para **PostgreSQL**. Ofrece rendimiento optimizado y gestión nativa de conexiones. |
| **`github.com/ollama/ollama/api`** | SDK oficial de Go para interactuar con la API de **Ollama**, permitiendo el envío de mensajes de chat y definición de *Tools / Function Calling*. |
| **`github.com/joho/godotenv`** | Carga automáticamente variables de entorno desde un archivo `.env` al entorno de ejecución de Go. |

### Paquetes de la Librería Estándar de Go

- **`net/http`**: Creación del servidor web, controladores (*handlers*) y cliente HTTP con tiempos de espera configurables.
- **`context`**: Manejo de contextos de ejecución y *timeouts* para las consultas SQL y llamadas a Ollama.
- **`encoding/json`**: Serialización y deserialización de estructuras JSON de las peticiones y respuestas HTTP.
- **`strings` & `fmt`**: Manipulación de cadenas de texto (limpieza de SQL, remoción de etiquetas markdown o punto y coma final) y formateo de logs.
- **`log` & `os`**: Lectura de variables del sistema y registro de errores críticos en la consola.

---

## 📄 Descripción Técnica de los Métodos

### 1. `main()`
* **Tipo:** Función principal de entrada.
* **Descripción:** 
  1. Carga las variables del archivo `.env` (`DATABASE_URL`, `OLLAMA_URL`, `MODEL`).
  2. Inicializa el pool de conexiones a PostgreSQL mediante `pgxpool.ParseConfig` y deshabilita SSL explícitamente (`TLSConfig = nil`).
  3. Ejecuta `db.Ping(ctx)` para verificar la conectividad con la base de datos antes de iniciar el servidor HTTP.
  4. Registra las rutas `/consulta` y `/consultar`.
  5. Inicia el servidor HTTP escuchando en el puerto `:8080`.

---

### 2. `consultaSql(w http.ResponseWriter, r *http.Request)`
* **Tipo:** Handler HTTP (`http.HandlerFunc`).
* **Rutas:** `POST /consulta`, `POST /consultar`.
* **Descripción:** 
  1. Valida que la petición entrante sea de tipo `POST` y decodifica el cuerpo JSON (`PreguntaRequest`).
  2. Crea un cliente HTTP para Ollama asignando un *timeout* de 90 segundos.
  3. Define la herramienta o función SQL (`api.Tool`) indicando a Ollama que debe generar la propiedad `query_sql`.
  4. Envía el `SystemPrompt` junto con la pregunta del usuario a Ollama usando `ollamaClient.Chat`.
  5. Extrae la consulta SQL generada en la llamada de función (`ToolCalls`).
  6. Aplica reglas de limpieza sobre la cadena devuelta (elimina sintaxis markdown tipo ` ```sql ` y puntos y coma al final `;`).
  7. Llama a `esConsultaSegura()` para verificar la validez de la consulta.
  8. Llama a `ejecutarQueryDinamica()` para procesar el SQL en PostgreSQL.
  9. Responde al cliente en formato JSON con la pregunta inicial, el SQL ejecutado y los registros mapeados (`RespuestaResponse`).

---

### 3. `esConsultaSegura(query string) bool`
* **Tipo:** Función auxiliar de seguridad.
* **Descripción:** 
  Analiza la cadena de texto SQL para validar que solo comience con sentencias de lectura (`SELECT` o `WITH`). Revisa que la consulta no contenga palabras reservadas peligrosas de modificación o manipulación de datos/esquema (`DELETE`, `UPDATE`, `INSERT`, `DROP`, `ALTER`, `TRUNCATE`, `EXEC`, `GRANT`). Retorna `true` si es segura o `false` en caso contrario.

---

### 4. `ejecutarQueryDinamica(ctx context.Context, pool *pgxpool.Pool, query string) ([]map[string]any, error)`
* **Tipo:** Función auxiliar de acceso a base de datos.
* **Descripción:** 
  Ejecuta la consulta enviada mediante `pool.Query`. Obtiene los nombres de las columnas retornadas con `rows.FieldDescriptions()` y crea un slice dinámico de punteros `valuePtrs` para realizar un `rows.Scan()` genérico. Mapea cada fila a una estructura `map[string]any` convirtiendo slices de bytes a cadenas legibles, y devuelve una lista de mapas compatible con la serialización JSON.

---

## ⚙️ Variables de Entorno `.env`

Para ejecutar el proyecto localmente, crea un archivo `.env` en la raíz con las siguientes variables:

```env
DATABASE_URL=postgres://postgres:tu_password@127.0.0.1:5432/ollama_db?sslmode=disable
OLLAMA_URL=http://localhost:11434
MODEL=llama3.2