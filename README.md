# go-musthave-metrics-tpl

Шаблон репозитория для трека «Сервер сбора метрик и алертинга».

## Начало работы

1. Склонируйте репозиторий в любую подходящую директорию на вашем компьютере.
2. В корне репозитория выполните команду `go mod init <name>` (где `<name>` — адрес вашего репозитория на GitHub без префикса `https://`) для создания модуля.

## Обновление шаблона

Чтобы иметь возможность получать обновления автотестов и других частей шаблона, выполните команду:

```
git remote add -m v2 template https://github.com/Yandex-Practicum/go-musthave-metrics-tpl.git
```

Для обновления кода автотестов выполните команду:

```
git fetch template && git checkout template/v2 .github
```

Затем добавьте полученные изменения в свой репозиторий.

## Запуск автотестов

Для успешного запуска автотестов называйте ветки `iter<number>`, где `<number>` — порядковый номер инкремента. Например, в ветке с названием `iter4` запустятся автотесты для инкрементов с первого по четвёртый.

При мёрже ветки с инкрементом в основную ветку `main` будут запускаться все автотесты.

Подробнее про локальный и автоматический запуск читайте в [README автотестов](https://github.com/Yandex-Practicum/go-autotests).

## Структура проекта

Приведённая в этом репозитории структура проекта является рекомендуемой, но не обязательной.

Это лишь пример организации кода, который поможет вам в реализации сервиса.

При необходимости можно вносить изменения в структуру проекта, использовать любые библиотеки и предпочитаемые структурные паттерны организации кода приложения, например:
- **DDD** (Domain-Driven Design)
- **Clean Architecture**
- **Hexagonal Architecture**
- **Layered Architecture**

## Профилирование и оптимизация

В [BenchmarkMetricsPipeline](cmd/server/benchmark_test.go) агент отправляет подписанный
gzip-запрос с 160 значениями метрик через роутер сервера в `MemStorage`.
В [исходном профиле](profiles/base.pprof) за прогон выделено **2 411,41 МиБ**,
в [итоговом](profiles/result.pprof) — **175,25 МиБ**. Снижение составило **92,7 %**.
Показатель `alloc_space` суммирует все выделения памяти за прогон, включая уже освобождённую память.

### Что изменилось в профилях

В разности `result − base` отрицательные значения означают экономию памяти.
Столбец `flat` показывает, сколько памяти выделила сама функция.
В `cum` входит также память, выделенная вызванными ею функциями.

- **Сжатие дало наибольшую экономию.** Агент и сервер переиспользуют `gzip.Writer`,
  а сервер также переиспользует `gzip.Reader` и его входной буфер через `Reset`.
  Для `flate.NewWriter` объём `cum` сократился с 1 427 до 1,43 МиБ,
  для `gzip.NewReader` — с 86,55 до 43,27 МиБ. Рабочие буферы остаются в памяти между запросами.
- **Тело запроса читается один раз.** Проверка подписи, логирование и обработчик используют
  общий буфер. Из **+18,32 МиБ** в столбце `cum` у новой функции `requestbody.Bytes`
  18,25 МиБ приходится на первое чтение через `io.ReadAll`. Повторное чтение
  в логгере исчезло, и суммарный `flat` у `io.ReadAll` снизился с 53,83 до 35,89 МиБ.
  До конца обработки запроса в памяти остаётся всё распакованное тело.
- **Хранилище заранее резервирует место для результатов пакета** при первом успешном
  обновлении и проверяет наличие ключа напрямую в `map`. В `MemStorage.BatchUpdate`
  объём `flat` снизился с 37,66 до 10,38 МиБ. Если часть метрик невалидна,
  часть зарезервированной ёмкости остаётся свободной.

### Дополнительные замеры после ревью

Сохранённые профили относятся к последовательной обработке без синхронной записи файла.
Позже `BatchUpdate` стал брать одну блокировку и записывать одну резервную копию на пакет,
а `WriterCache` перешёл с одного свободного `gzip.Writer` на `sync.Pool`.
Эти изменения измерены отдельно. В таблице приведены медианы пяти прогонов
на Apple M2 Pro, Go 1.27.4, `GOMAXPROCS=8`.

| Сценарий | Время на операцию до → после | Байт на операцию до → после |
|---|---:|---:|
| 33 метрики в памяти | 1,47 → 1,36 мкс | 2 312 → 2 312 |
| 33 метрики с записью в файл (`-i 0`) | 2 038 → 67,3 мкс | 154 639 → 6 941 |
| Параллельное gzip-сжатие | 1 042 → 245 нс | 15 244 → 3 |

При `-i 0` другие запросы ждут окончания записи всего пакета. Пул позволяет повторно
использовать несколько потоков сжатия, но сборщик мусора может удалить их из пула.

Повторить замеры на текущей версии и сравнить сохранённые профили можно из корня проекта.

```sh
go test -p 1 -run '^$' -bench '^BenchmarkWriterCacheParallel$|^BenchmarkMemStorage$/^BatchUpdate' \
  -count=5 -benchmem -benchtime=500ms -cpu=8 ./internal/compression ./internal/repository
go run cmd/pprof -top -alloc_space -diff_base=profiles/base.pprof profiles/result.pprof
```

<details>
<summary>Полный вывод сравнения профилей</summary>

```console
$ pprof -top -diff_base=profiles/base.pprof profiles/result.pprof
File: server.test
Type: alloc_space
Time: 2026-12-25 14:31:30 MSK
Showing nodes accounting for -2260705.45kB, 91.55% of 2469287.09kB total
Dropped 208 nodes (cum <= 12346.43kB)
      flat  flat%   sum%        cum   cum%
 -783216kB 31.72% 31.72%  -783216kB 31.72%  compress/flate.newFastEnc (inline)
 -639360kB 25.89% 57.61%  -639360kB 25.89%  compress/flate.(*fastGen).addBlock
 -527472kB 21.36% 78.97% -1459788.75kB 59.12%  compress/flate.NewWriter (inline)
 -127872kB  5.18% 84.15% -932316.75kB 37.76%  compress/flate.(*compressor).init
  -31968kB  1.29% 85.45%   -31968kB  1.29%  compress/flate.(*dictDecoder).init (inline)
  -31500kB  1.28% 86.72%   -31500kB  1.28%  bytes.growSlice
  -28872kB  1.17% 87.89%   -28872kB  1.17%  regexp.(*bitState).reset
-27937.50kB  1.13% 89.02% -27940.76kB  1.13%  github.com/k057ya/go-metrics/internal/repository.(*MemStorage).BatchUpdate
-18481.50kB  0.75% 89.77% -18481.50kB  0.75%  compress/flate.newHuffmanEncoder (inline)
  -18375kB  0.74% 90.51% -18372.98kB  0.74%  io.ReadAll
-12901.50kB  0.52% 91.04% -12901.50kB  0.52%  slices.Grow[go.shape.[]uint8,go.shape.uint8] (inline)
-7523.72kB   0.3% 91.34% -39491.77kB  1.60%  compress/flate.NewReader
-2747.25kB  0.11% 91.45% -21228.75kB  0.86%  compress/flate.newHuffmanBitWriter
-1823.62kB 0.074% 91.53% -20630.59kB  0.84%  encoding/json/v2.makeStructArshaler.func2
 -687.50kB 0.028% 91.55% -44312.67kB  1.79%  compress/gzip.NewReader (inline)
   23.53kB 0.00095% 91.55% 18757.95kB  0.76%  github.com/k057ya/go-metrics/internal/requestbody.Bytes
    8.70kB 0.00035% 91.55% -1208726.01kB 48.95%  github.com/k057ya/go-metrics/internal/middleware.compress.func1
    0.05kB 1.9e-06% 91.55% -39491.72kB  1.60%  compress/gzip.(*Reader).readHeader
   -0.05kB 1.9e-06% 91.55% -2289495.83kB 92.72%  github.com/go-resty/resty/v2.(*Client).execute
   -0.05kB 1.9e-06% 91.55% -84712.26kB  3.43%  github.com/k057ya/go-metrics/internal/handler.UpdateBatchHandler
   -0.05kB 1.9e-06% 91.55% -114750.09kB  4.65%  github.com/k057ya/go-metrics/internal/middleware.Log.func1.1
         0     0% 91.55%   -31500kB  1.28%  bytes.(*Buffer).ReadFrom
         0     0% 91.55%   -31500kB  1.28%  bytes.(*Buffer).grow
         0     0% 91.55%  -639360kB 25.89%  compress/flate.(*Writer).Close (inline)
         0     0% 91.55%  -639360kB 25.89%  compress/flate.(*compressor).close
         0     0% 91.55%  -639360kB 25.89%  compress/flate.(*compressor).deflateFast
         0     0% 91.55%  -639360kB 25.89%  compress/flate.(*fastEncL6).encode
         0     0% 91.55% -43585.42kB  1.77%  compress/gzip.(*Reader).Reset
         0     0% 91.55%  -639360kB 25.89%  compress/gzip.(*Writer).Close
         0     0% 91.55% -1459788.75kB 59.12%  compress/gzip.(*Writer).Write
         0     0% 91.55% -21394.48kB  0.87%  encoding/json.Marshal (inline)
         0     0% 91.55% -12901.50kB  0.52%  encoding/json/internal/jsonwire.AppendQuote
         0     0% 91.55% -21394.48kB  0.87%  encoding/json/v2.Marshal
         0     0% 91.55% -20641.23kB  0.84%  encoding/json/v2.makeSliceArshaler.func2
         0     0% 91.55%   -12948kB  0.52%  encoding/json/v2.makeStringArshaler.func1
         0     0% 91.55% -21273.99kB  0.86%  encoding/json/v2.marshalEncode
         0     0% 91.55% -1209376.14kB 48.98%  github.com/go-chi/chi/v5.(*Mux).ServeHTTP
         0     0% 91.55% -84719.05kB  3.43%  github.com/go-chi/chi/v5.(*Mux).routeHTTP
         0     0% 91.55% -1208726.01kB 48.95%  github.com/go-chi/chi/v5/middleware.StripSlashes.func1
         0     0% 91.55% -1061449.59kB 42.99%  github.com/go-resty/resty/v2.(*Client).executeBefore
         0     0% 91.55% -2289804.31kB 92.73%  github.com/go-resty/resty/v2.(*Request).Execute
         0     0% 91.55% -2289804.31kB 92.73%  github.com/go-resty/resty/v2.(*Request).Post (inline)
         0     0% 91.55% -29559.65kB  1.20%  github.com/go-resty/resty/v2.IsJSONType (inline)
         0     0% 91.55% -11482.54kB  0.47%  github.com/go-resty/resty/v2.parseRequestHeader
         0     0% 91.55% -18077.11kB  0.73%  github.com/go-resty/resty/v2.parseResponseBody
         0     0% 91.55% -2289804.26kB 92.73%  github.com/k057ya/go-metrics/cmd/server.BenchmarkMetricsPipeline
         0     0% 91.55% -84712.26kB  3.43%  github.com/k057ya/go-metrics/cmd/server.newRouter.func5
         0     0% 91.55% -1209963.52kB 49.00%  github.com/k057ya/go-metrics/cmd/server.routerTransport.RoundTrip
         0     0% 91.55% -2289804.31kB 92.73%  github.com/k057ya/go-metrics/internal/agent.(*HTTPClient).RequestContext
         0     0% 91.55% -2289804.31kB 92.73%  github.com/k057ya/go-metrics/internal/agent.(*HTTPClient).RequestContext.func1
         0     0% 91.55% -1049730.47kB 42.51%  github.com/k057ya/go-metrics/internal/agent.(*HTTPClient).useGzip.func1
         0     0% 91.55% -2289804.31kB 92.73%  github.com/k057ya/go-metrics/internal/errorshandler.WithRetry
         0     0% 91.55% -844629.73kB 34.21%  github.com/k057ya/go-metrics/internal/middleware.CheckAndSign.func1.1
         0     0% 91.55% -1208726.01kB 48.95%  github.com/k057ya/go-metrics/internal/middleware.WithClientIP.func1
         0     0% 91.55%  -319680kB 12.95%  github.com/k057ya/go-metrics/internal/middleware.compress.func1.1
         0     0% 91.55%  -321750kB 13.03%  github.com/k057ya/go-metrics/internal/middleware.compressedWriter.Close (inline)
         0     0% 91.55% -729894.38kB 29.56%  github.com/k057ya/go-metrics/internal/middleware.compressedWriter.Write
         0     0% 91.55% -11593.44kB  0.47%  go.uber.org/zap.(*SugaredLogger).Infow
         0     0% 91.55% -11593.44kB  0.47%  go.uber.org/zap.(*SugaredLogger).log
         0     0% 91.55% -1209971.21kB 49.00%  net/http.(*Client).Do (inline)
         0     0% 91.55% -1209971.21kB 49.00%  net/http.(*Client).do
         0     0% 91.55% -1209971.21kB 49.00%  net/http.(*Client).send
         0     0% 91.55% -1208726.01kB 48.95%  net/http.HandlerFunc.ServeHTTP
         0     0% 91.55% -1209971.21kB 49.00%  net/http.send
         0     0% 91.55% -29559.74kB  1.20%  regexp.(*Regexp).MatchString (inline)
         0     0% 91.55% -29559.65kB  1.20%  regexp.(*Regexp).backtrack
         0     0% 91.55% -29559.74kB  1.20%  regexp.(*Regexp).doMatch (inline)
         0     0% 91.55% -29559.74kB  1.20%  regexp.(*Regexp).find
         0     0% 91.55% -2289804.26kB 92.73%  testing.(*B).run1.func1
         0     0% 91.55% -2289804.46kB 92.73%  testing.(*B).runN
```

</details>
