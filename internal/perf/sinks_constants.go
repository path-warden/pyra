package perf

import "regexp"

// Sink classes (the finding a sink produces) and kinds (what it does).
const (
	ClassIO           = "io"
	ClassQuery        = "query"
	ClassRegexCompile = "regex_compile"

	KindFS         = "fs"
	KindNetwork    = "network"
	KindSubprocess = "subprocess"
	KindQuery      = "query"
	KindRegex      = "regex"
)

// Sink describes a call that is costly to repeat per loop iteration.
// Batchable reports that the library offers a batch, bulk, or hoisted form,
// which makes a repeated call actionable (OKF-GZQ0FA2VP32F REQ-107, REQ-109).
type Sink struct {
	Class     string
	Kind      string
	Library   string
	Batchable bool
}

// sinkRule matches a normalized callee (whitespace removed, argument lists
// collapsed to "()", constructions written "new T") in the listed languages.
type sinkRule struct {
	langs   []string
	pattern *regexp.Regexp
	sink    Sink
	doc     string // the library documentation the entry was taken from
}

var (
	langsGo     = []string{"go"}
	langsPy     = []string{"python"}
	langsJS     = []string{"javascript", "typescript", "tsx"}
	langsJava   = []string{"java"}
	langsKotlin = []string{"kotlin"}
	langsJVM    = []string{"java", "kotlin"}
	langsRust   = []string{"rust"}
	langsC      = []string{"c", "cpp"}
	langsCpp    = []string{"cpp"}
)

func rule(langs []string, pattern string, s Sink, doc string) sinkRule {
	return sinkRule{langs: langs, pattern: regexp.MustCompile(pattern), sink: s, doc: doc}
}

var (
	fsSink         = func(lib string) Sink { return Sink{Class: ClassIO, Kind: KindFS, Library: lib} }
	networkSink    = func(lib string) Sink { return Sink{Class: ClassIO, Kind: KindNetwork, Library: lib, Batchable: true} }
	subprocessSink = func(lib string) Sink { return Sink{Class: ClassIO, Kind: KindSubprocess, Library: lib} }
	querySink      = func(lib string) Sink { return Sink{Class: ClassQuery, Kind: KindQuery, Library: lib, Batchable: true} }
	regexSink      = func(lib string) Sink {
		return Sink{Class: ClassRegexCompile, Kind: KindRegex, Library: lib, Batchable: true}
	}
)

// sinkRules is the clean-room sink table (OKF-GZQ0FA2VP32F REQ-101–REQ-103,
// REQ-606). Every entry cites the library documentation it was derived from.
// Rules are tried in order; the first match wins. Network calls are
// batchable (concurrent or bulk requests); file-system and subprocess calls
// have no general batch form, so they are labelled expected (REQ-109).
var sinkRules = []sinkRule{
	// ---- Go ----
	rule(langsGo, `^os\.(ReadFile|WriteFile|Open|OpenFile|Create|Stat|Lstat|ReadDir|Remove|RemoveAll|Mkdir|MkdirAll|Rename|Chmod)$`, fsSink("os"), "https://pkg.go.dev/os"),
	rule(langsGo, `^(ioutil)\.(ReadFile|WriteFile|ReadDir|ReadAll)$`, fsSink("io/ioutil"), "https://pkg.go.dev/io/ioutil"),
	rule(langsGo, `^filepath\.(Walk|WalkDir|Glob)$`, fsSink("path/filepath"), "https://pkg.go.dev/path/filepath"),
	rule(langsGo, `^http\.(Get|Post|Head|PostForm)$`, networkSink("net/http"), "https://pkg.go.dev/net/http#Get"),
	rule(langsGo, `(?i)client\.(Do|Get|Post|Head|PostForm)$`, networkSink("net/http"), "https://pkg.go.dev/net/http#Client.Do"),
	rule(langsGo, `^net\.(Dial|DialTimeout)$`, networkSink("net"), "https://pkg.go.dev/net#Dial"),
	rule(langsGo, `^exec\.(Command|CommandContext)$`, subprocessSink("os/exec"), "https://pkg.go.dev/os/exec#Command"),
	rule(langsGo, `(?i)(^|\.)(db|tx|conn|stmt|pool|sqldb)\.(Query|QueryRow|QueryContext|QueryRowContext|Exec|ExecContext|Get|Select|Queryx|QueryRowx|NamedExec|NamedQuery)$`, querySink("database/sql, sqlx"), "https://pkg.go.dev/database/sql#DB.Query; https://pkg.go.dev/github.com/jmoiron/sqlx"),
	rule(langsGo, `(?i)^(db|tx|gdb|orm)\.(.+\.)?(First|Find|Take|Last|Create|Save|Delete|Update|Updates|Count|Scan|Pluck|Raw)$`, querySink("gorm"), "https://gorm.io/docs/query.html"),
	rule(langsGo, `^regexp\.(MustCompile|Compile|MustCompilePOSIX|CompilePOSIX|MatchString|Match)$`, regexSink("regexp"), "https://pkg.go.dev/regexp#MustCompile"),

	// ---- Python ----
	rule(langsPy, `^(open|io\.open)$`, fsSink("builtins"), "https://docs.python.org/3/library/functions.html#open"),
	rule(langsPy, `^os\.(listdir|stat|remove|unlink|rename|makedirs|mkdir|scandir|walk)$`, fsSink("os"), "https://docs.python.org/3/library/os.html"),
	rule(langsPy, `^os\.path\.(exists|getsize|isfile|isdir|getmtime)$`, fsSink("os.path"), "https://docs.python.org/3/library/os.path.html"),
	rule(langsPy, `\.(read_text|read_bytes|write_text|write_bytes)$`, fsSink("pathlib"), "https://docs.python.org/3/library/pathlib.html"),
	rule(langsPy, `^shutil\.(copy|copy2|copyfile|copytree|move|rmtree)$`, fsSink("shutil"), "https://docs.python.org/3/library/shutil.html"),
	rule(langsPy, `^(requests|httpx)\.(get|post|put|delete|patch|head|request)$`, networkSink("requests, httpx"), "https://requests.readthedocs.io/en/latest/api/; https://www.python-httpx.org/api/"),
	rule(langsPy, `^(urllib\.request\.)?urlopen$`, networkSink("urllib.request"), "https://docs.python.org/3/library/urllib.request.html"),
	rule(langsPy, `(?i)(session|client)\.(get|post|put|delete|patch|head|request)$`, networkSink("requests.Session, httpx.Client"), "https://requests.readthedocs.io/en/latest/user/advanced/#session-objects"),
	rule(langsPy, `^subprocess\.(run|call|check_call|check_output|Popen)$`, subprocessSink("subprocess"), "https://docs.python.org/3/library/subprocess.html"),
	rule(langsPy, `^os\.(system|popen)$`, subprocessSink("os"), "https://docs.python.org/3/library/os.html#os.system"),
	rule(langsPy, `(?i)(^|\.)(cursor|cur|conn|connection|session|db)\.(execute|executemany|query|scalars|scalar)$`, querySink("DB-API, SQLAlchemy"), "https://peps.python.org/pep-0249/; https://docs.sqlalchemy.org/en/20/orm/session_api.html"),
	rule(langsPy, `\.objects\.`, querySink("Django ORM"), "https://docs.djangoproject.com/en/stable/topics/db/queries/"),
	rule(langsPy, `^re\.compile$`, regexSink("re"), "https://docs.python.org/3/library/re.html#re.compile"),

	// ---- JavaScript / TypeScript ----
	rule(langsJS, `^(fs\.)?[a-zA-Z]+Sync$`, fsSink("node:fs"), "https://nodejs.org/api/fs.html#synchronous-api"),
	rule(langsJS, `^(fs\.promises|fsp|fs)\.(readFile|writeFile|readdir|stat|access|mkdir|unlink|rm|appendFile|open)$`, fsSink("node:fs"), "https://nodejs.org/api/fs.html#promises-api"),
	rule(langsJS, `^fetch$`, networkSink("fetch"), "https://developer.mozilla.org/en-US/docs/Web/API/Window/fetch"),
	rule(langsJS, `^axios(\.(get|post|put|delete|patch|request|head))?$`, networkSink("axios"), "https://axios-http.com/docs/api_intro"),
	rule(langsJS, `^(http|https)\.(get|request)$`, networkSink("node:http"), "https://nodejs.org/api/http.html#httprequesturl-options-callback"),
	rule(langsJS, `^(child_process\.|cp\.)(exec|execSync|spawn|spawnSync|execFile|execFileSync)$`, subprocessSink("node:child_process"), "https://nodejs.org/api/child_process.html"),
	rule(langsJS, `^prisma\.[A-Za-z_$]+\.(findUnique|findFirst|findMany|create|createMany|update|updateMany|delete|deleteMany|upsert|count|aggregate)$`, querySink("Prisma"), "https://www.prisma.io/docs/orm/reference/prisma-client-reference"),
	rule(langsJS, `^prisma\.\$(queryRaw|executeRaw|queryRawUnsafe|executeRawUnsafe)$`, querySink("Prisma"), "https://www.prisma.io/docs/orm/prisma-client/using-raw-sql/raw-queries"),
	rule(langsJS, `(?i)(repository|repo|manager|datasource)\.(find|findOne|findOneBy|findBy|save|query|count|delete|update|insert)$`, querySink("TypeORM"), "https://typeorm.io/working-with-repository"),
	rule(langsJS, `^knex\(\)`, querySink("Knex"), "https://knexjs.org/guide/query-builder.html"),
	rule(langsJS, `(?i)(^|\.)(pool|client|db|pg)\.query$`, querySink("node-postgres"), "https://node-postgres.com/apis/pool#poolquery"),
	rule(langsJS, `^(new )?RegExp$`, regexSink("RegExp"), "https://developer.mozilla.org/en-US/docs/Web/JavaScript/Reference/Global_Objects/RegExp/RegExp"),

	// ---- Java and Kotlin (shared JVM libraries) ----
	rule(langsJVM, `^Files\.(readAllLines|readAllBytes|readString|write|writeString|lines|list|walk|newBufferedReader|newInputStream|exists|size|delete|copy|move)$`, fsSink("java.nio.file.Files"), "https://docs.oracle.com/en/java/javase/21/docs/api/java.base/java/nio/file/Files.html"),
	rule(langsJVM, `^(new )?(FileInputStream|FileReader|FileOutputStream|FileWriter|RandomAccessFile)$`, fsSink("java.io"), "https://docs.oracle.com/en/java/javase/21/docs/api/java.base/java/io/package-summary.html"),
	rule(langsJVM, `(?i)client\.(send|sendAsync)$`, networkSink("java.net.http.HttpClient"), "https://docs.oracle.com/en/java/javase/21/docs/api/java.net.http/java/net/http/HttpClient.html"),
	rule(langsJVM, `\.openConnection$`, networkSink("java.net.URL"), "https://docs.oracle.com/en/java/javase/21/docs/api/java.base/java/net/URL.html#openConnection()"),
	rule(langsJVM, `(?i)resttemplate\.(getForObject|getForEntity|postForObject|postForEntity|exchange|put|delete)$`, networkSink("Spring RestTemplate"), "https://docs.spring.io/spring-framework/docs/current/javadoc-api/org/springframework/web/client/RestTemplate.html"),
	rule(langsJVM, `^(new )?ProcessBuilder$`, subprocessSink("java.lang.ProcessBuilder"), "https://docs.oracle.com/en/java/javase/21/docs/api/java.base/java/lang/ProcessBuilder.html"),
	rule(langsJVM, `^Runtime\.getRuntime\(\)\.exec$`, subprocessSink("java.lang.Runtime"), "https://docs.oracle.com/en/java/javase/21/docs/api/java.base/java/lang/Runtime.html#exec(java.lang.String%5B%5D)"),
	rule(langsJVM, `(?i)(^|\.)(statement|stmt|ps|pstmt|preparedstatement|conn|connection)\.(execute|executeQuery|executeUpdate|executeLargeUpdate)$`, querySink("JDBC"), "https://docs.oracle.com/en/java/javase/21/docs/api/java.sql/java/sql/Statement.html"),
	rule(langsJVM, `(?i)(^|\.)(em|entitymanager)\.(find|createQuery|createNativeQuery|persist|merge|remove|getReference)$`, querySink("JPA EntityManager"), "https://jakarta.ee/specifications/persistence/3.1/apidocs/jakarta.persistence/jakarta/persistence/entitymanager"),
	rule(langsJVM, `(?i)repository\.(find\w*|save\w*|delete\w*|count\w*|exists\w*)$`, querySink("Spring Data repositories"), "https://docs.spring.io/spring-data/jpa/reference/repositories/query-methods-details.html"),
	rule(langsJVM, `(?i)jdbctemplate\.(query\w*|update|execute|batchUpdate)$`, querySink("Spring JdbcTemplate"), "https://docs.spring.io/spring-framework/docs/current/javadoc-api/org/springframework/jdbc/core/JdbcTemplate.html"),
	rule(langsJVM, `^Pattern\.(compile|matches)$`, regexSink("java.util.regex.Pattern"), "https://docs.oracle.com/en/java/javase/21/docs/api/java.base/java/util/regex/Pattern.html#compile(java.lang.String)"),
	rule(langsKotlin, `\.(readText|readLines|readBytes|writeText|writeBytes|appendText|forEachLine)$`, fsSink("kotlin.io"), "https://kotlinlang.org/api/core/kotlin-stdlib/kotlin.io/java.io.-file/read-text.html"),
	rule(langsKotlin, `(?i)\w*table\.(selectAll|select|insert|insertAndGetId|update|deleteWhere|batchInsert)$`, querySink("Exposed"), "https://jetbrains.github.io/Exposed/dsl-crud-operations.html"),
	rule(langsKotlin, `^(Regex|\w+\.toRegex)$`, regexSink("kotlin.text.Regex"), "https://kotlinlang.org/api/core/kotlin-stdlib/kotlin.text/-regex/"),
	rule(langsKotlin, `\.toRegex$`, regexSink("kotlin.text.Regex"), "https://kotlinlang.org/api/core/kotlin-stdlib/kotlin.text/to-regex.html"),

	// ---- Rust ----
	rule(langsRust, `^((std|tokio)::)?fs::(read|read_to_string|write|read_dir|metadata|remove_file|remove_dir_all|create_dir_all|copy|rename)$`, fsSink("std::fs, tokio::fs"), "https://doc.rust-lang.org/std/fs/index.html"),
	rule(langsRust, `^((std|tokio)::fs::)?File::(open|create)$`, fsSink("std::fs::File"), "https://doc.rust-lang.org/std/fs/struct.File.html"),
	rule(langsRust, `^reqwest::(blocking::)?get$`, networkSink("reqwest"), "https://docs.rs/reqwest/latest/reqwest/fn.get.html"),
	rule(langsRust, `(?i)client\.(get|post|put|delete|patch|head|request|execute)(\(\)\..*)?$`, networkSink("reqwest::Client"), "https://docs.rs/reqwest/latest/reqwest/struct.Client.html"),
	rule(langsRust, `^((std|tokio)::process::)?Command::new$`, subprocessSink("std::process::Command"), "https://doc.rust-lang.org/std/process/struct.Command.html"),
	rule(langsRust, `^sqlx::(query|query_as|query_scalar)`, querySink("sqlx"), "https://docs.rs/sqlx/latest/sqlx/fn.query.html"),
	rule(langsRust, `^(sqlx::)?(query|query_as|query_scalar)!$`, querySink("sqlx"), "https://docs.rs/sqlx/latest/sqlx/macro.query.html"),
	rule(langsRust, `::table.*\.(load|get_result|get_results|first|execute)$`, querySink("diesel"), "https://docs.diesel.rs/master/diesel/query_dsl/trait.RunQueryDsl.html"),
	rule(langsRust, `^(regex::)?(Regex|RegexBuilder)::new$`, regexSink("regex"), "https://docs.rs/regex/latest/regex/struct.Regex.html#method.new"),

	// ---- C and C++ ----
	rule(langsC, `^(fopen|freopen|fread|fwrite|fgets|fscanf|open|stat|opendir|readdir|unlink|rename)$`, fsSink("C stdio, POSIX"), "https://en.cppreference.com/w/c/io; https://pubs.opengroup.org/onlinepubs/9799919799/functions/open.html"),
	rule(langsCpp, `^new (std::)?(ifstream|ofstream|fstream)$`, fsSink("<fstream>"), "https://en.cppreference.com/w/cpp/io/basic_ifstream"),
	rule(langsCpp, `^std::filesystem::\w+$`, fsSink("<filesystem>"), "https://en.cppreference.com/w/cpp/filesystem"),
	rule(langsC, `^(system|popen|fork|execv|execvp|execve|execl|execlp)$`, subprocessSink("C stdlib, POSIX"), "https://en.cppreference.com/w/c/program/system; https://pubs.opengroup.org/onlinepubs/9799919799/functions/popen.html"),
	rule(langsC, `^(connect|send|recv|sendto|recvfrom|curl_easy_perform)$`, networkSink("POSIX sockets, libcurl"), "https://pubs.opengroup.org/onlinepubs/9799919799/functions/connect.html; https://curl.se/libcurl/c/curl_easy_perform.html"),
	rule(langsC, `^(sqlite3_exec|sqlite3_step|sqlite3_prepare|sqlite3_prepare_v2|sqlite3_prepare_v3|mysql_query|PQexec|PQexecParams)$`, querySink("SQLite, MySQL, libpq"), "https://www.sqlite.org/c3ref/exec.html; https://www.postgresql.org/docs/current/libpq-exec.html"),
	rule(langsC, `^regcomp$`, regexSink("POSIX regex"), "https://pubs.opengroup.org/onlinepubs/9799919799/functions/regcomp.html"),
	rule(langsCpp, `^new (std::)?(regex|wregex|basic_regex)$`, regexSink("<regex>"), "https://en.cppreference.com/w/cpp/regex/basic_regex/basic_regex"),
}

// stringConcatLangs are the languages where repeated `+=` on an immutable
// string copies the accumulator each time (REQ-104): Go strings, Java and
// Kotlin String, Python str, and JavaScript strings.
var stringConcatLangs = map[string]bool{"go": true, "java": true, "kotlin": true, "python": true, "javascript": true, "typescript": true, "tsx": true}

// awaitLangs have await expressions that serialize a statement loop (REQ-105).
var awaitLangs = map[string]bool{"javascript": true, "typescript": true, "tsx": true, "python": true, "rust": true}

// matchSink returns the first sink rule matching callee in lang.
func matchSink(lang, callee string) (Sink, bool) {
	for _, r := range sinkRules {
		for _, l := range r.langs {
			if l == lang && r.pattern.MatchString(callee) {
				return r.sink, true
			}
		}
	}
	return Sink{}, false
}
