# Аудит UAMonitor — 26 жовтня 2026

Проаналізовано поточну робочу копію: Fastify 3 + Prisma 3 + SQLite, SvelteKit prerelease + Svelte 3 + Vite 3. У репозиторії до перевірки вже були зміни залежностей, Compose, схеми БД та видалені міграції. Висновки стосуються цього стану, а не лише HEAD. Код застосунку й наявні зміни не виправлялися; додано цей звіт і JSON-результати аудиту. Команди збірки створили ігноровані артефакти.

Це огляд коду й локальні перевірки, не повний пентест. P1 — першочергово, P2 — наступний етап, P3 — покращення. Умовні ризики позначені окремо.

## Підсумок

Повноцінний локальний запуск зараз заблоковано помилками компіляції backend, відсутньою схемою SQLite та конфігурацією API. Основні ризики безпеки — застарілий HTML-санітайзер, включення конфігурації та локальних файлів у Docker-образ і дорогий публічний endpoint графіків без обмежень. Основні проблеми даних — помилкова реєстрація offline при збоях БД та відсутність контролю життєвого циклу опитування.

## Безпека

### 1. P1: DOMPurify із відомими XSS advisory у шляху відображення описів

**Де:** `frontend/src/lib/components/Markdown.svelte:7`, `pnpm-lock.yaml`.

У lockfile встановлено DOMPurify 2.5.8. Опис сервера проходить `marked` → `DOMPurify.sanitize` → `{@html}`. Для цієї версії audit знаходить XSS advisory, зокрема [GHSA-v2wj-7wpq-c8vv](https://github.com/advisories/GHSA-v2wj-7wpq-c8vv) та [GHSA-vhxf-7vqr-mrjg](https://github.com/advisories/GHSA-vhxf-7vqr-mrjg). Це релевантний шлях обробки HTML, хоча експлуатаційний payload саме для цього UI не перевірявся. Публічного endpoint запису описів у коді немає: ризик залежить від того, чи потрапляє в БД сторонній опис.

**Виправлення:** перейти на актуальну виправлену підтримувану версію DOMPurify, перевірити advisory на момент оновлення, обмежити HTML потрібними тегами/атрибутами й додати регресійні перевірки небезпечних описів. Не вимикати sanitization. Для SSR використовувати сумісну ініціалізацію з DOM або рендерити очищений HTML на сервері; звичайний Node import DOMPurify не надає браузерного DOM. Поточний закритий Modal зазвичай не виконує цей рендер на SSR.

### 2. P1: конфігурація та локальні файли потрапляють у Docker-образ

**Де:** `backend/Dockerfile:9`, `backend/Dockerfile:17`, `frontend/Dockerfile:9`.

Backend явно копіює `.env`. Обидва build context не мають `.dockerignore`, а `COPY . .` може включити локальні `.env`, SQLite, `node_modules` та build-артефакти. Значення секретів не виводилися й фактичний витік не підтверджувався; проблема в способі пакування. Видалення файлу в наступному Docker-шарі не прибирає його з попереднього.

**Виправлення:** передавати конфігурацію при запуску, прибрати `COPY .env`, додати `.dockerignore` у кожен context, копіювати лише потрібні файли. Multi-stage build, окремі production dependencies та непривілейований користувач зменшать розмір і наслідки компрометації. Якщо образ із секретами вже публікували — замінити ці секрети.

### 3. P1: дорогий публічний `/api/graph` можна використовувати для виснаження ресурсів

**Де:** `backend/src/routes/graph/get_all.ts:13`, `backend/src/routes/graph/get.ts:17`, `backend/src/index.ts`.

Для кожного сервера endpoint повторно читає всі статуси всіх серверів за добу. Немає rate limit, кешу чи пагінації; у `Status` немає індексу за датою. CORS не обмежує прямі HTTP-запити. За N серверів і H статусів за добу обробка наближається до N×H плюс сканування/сортування БД; часті запити можуть заблокувати сервіс.

**Виправлення:** один запит статусів і групування за `serverId`; для `/:id` — фільтр `serverId` у SQL. Додати `@@index([serverId, date])` та, за планом глобального запиту, індекс `[date]`. Кешувати результат відповідно до 10-хвилинного циклу опитування, обмежити частоту запитів і обсяг відповіді. Профілювати перед додаванням зайвих індексів.

### 4. P2, умовний: серверні адреси та SRV можуть спрямувати опитування у внутрішню мережу

**Де:** `backend/src/jobs/servers.ts:20`.

`status(ip, port, { enableSRV: true })` відкриває мережеві з'єднання за адресою з БД. Якщо сторонній користувач може домогтися додавання своєї адреси/домену, DNS чи SRV можуть вести на loopback або приватну мережу. Це мережевий pivot/SSRF-подібний ризик із Minecraft-протоколом, а не доведений довільний HTTP SSRF. Публічної реєстрації серверів у цьому коді немає.

**Виправлення:** перевіряти hostname і порт, контролювати адреси після DNS/SRV resolution, заборонити приватні/службові діапазони включно з IPv6. Найнадійніше — egress firewall для worker: перевірка DNS сама по собі не усуває rebinding. Обмежити розмір favicon і довжини зовнішніх текстів перед збереженням.

### 5. P2: залежності потребують контрольованого оновлення

Онлайн `npm audit` для `backend/package-lock.json`: **22 пакети з попередженнями** — 2 critical, 14 high, 4 moderate, 2 low. Це не 22 доведені експлойти. Critical у цьому звіті — `form-data` та `proxy-addr`; Axios і WebSocket не імпортуються застосунком, `trustProxy` не ввімкнено, тому досяжність відповідних advisory не встановлена.

`pnpm audit` для workspace: **175 записів за методикою pnpm** — 1 critical, 71 high, 82 moderate, 21 low. Ці числа не можна складати з npm audit чи порівнювати один до одного: різні lockfile, набори версій і спосіб підрахунку. Метадані цього pnpm-звіту не дають надійного розділення dev/runtime. Збережено `audit-workspace.json` і `backend/audit-backend.json`.

Vite також має [advisory про доступ сторонніх сайтів до dev server](https://github.com/advisories/GHSA-vg6x-rcgg-rjx6); це ризик середовища розробки, не автоматично production adapter-node.

**Виправлення:** обрати один package manager та lockfile, зафіксувати версії runtime й менеджера, видалити непотрібні залежності. Оновлювати узгоджено Fastify + plugins, Prisma + client, SvelteKit + adapter + Svelte + Vite. Не запускати сліпо `audit fix --force`: major upgrades потребують перевірки API. Docker повинен використовувати той самий lockfile і frozen install, а не `npm i` без lockfile.

## Помилки та виправлення

### 6. P1: backend не збирається й не стартує штатними командами

**Де:** `backend/tsconfig.json:2`, `backend/package.json`.

`npm run build` завершується TS2688 щодо `ajv-errors` і TS6046: встановлений `@tsconfig/node16` задає module, який не підтримує TypeScript 4.6.4. `esModuleInterop` і `resolveJsonModule` помилково розміщені поза `compilerOptions`. TypeScript при цьому може emit-ити JS попри помилки. Наступний `npm start` падає з `ReferenceError: __dirname is not defined in ES module scope` у `dist/index.js`.

**Виправлення:** узгодити TypeScript із tsconfig preset, прибрати непотрібний stub `@types/ajv-errors`, перенести compiler options усередину `compilerOptions`; свідомо обрати CommonJS або ESM. Для CommonJS явно задати сумісні module/moduleResolution; для ESM переписати `require`/`__dirname`. Увімкнути `noEmitOnError`, чисту збірку й CI-перевірку запуску.

### 7. P1: SQLite не ініціалізована, міграції видалені, Docker persistence неоднозначна

**Де:** `backend/prisma/schema.prisma`, видалені `backend/prisma/migrations`, `docker-compose.yml:11`, `backend/Dockerfile:11`.

Read-only запит Prisma `server.count()` повернув `The table main.Server does not exist`. `prisma migrate deploy` не створить бізнес-таблиці без відповідних міграцій. У Docker schema спочатку копіюється в `/app/schema.prisma`, а потім у `/app/prisma/schema.prisma`; відносний `file:./dev.db` залежить від розташування schema. Volume монтує `/app/dev.db`, тоді як runtime може звертатися до `/app/prisma/dev.db`. Наявний untracked файл — `backend/prisma/dev.db`, а mount використовує `backend/dev.db`.

**Виправлення:** створити коректну початкову SQLite-міграцію, додати seed і перевірити розгортання з нуля. Вказати абсолютний контейнерний шлях, наприклад `file:/data/dev.db`, та монтувати каталог `/data`, щоб journal/WAL теж зберігалися. Виконувати міграції на етапі deploy/startup із контролем помилок, не під час build. Не робити reset наявної БД без резервної копії. Додати SQLite-файли до `.gitignore`.

### 8. P1: production frontend прив'язаний до чужого hostname, `/api` не проксійовано

**Де:** `frontend/src/routes/(root)/+page.ts:12`, `frontend/src/routes/(embed)/s/[server]/+page.ts`, `frontend/src/lib/api.ts:10`, `docker-compose.yml`.

SSR завантажує дані з `http://stats.m0e.space`, browser — з локального `/api`. Compose піднімає два порти, але не додає reverse proxy; frontend `/api/servers` фактично повернув 404. SSR на новому deployment залежатиме від стороннього домену й незашифрованого HTTP. Backend CORS дозволяє тільки `http://127.0.0.1:3000`, що не відповідає типовому Vite origin чи Compose frontend port.

**Виправлення:** конфігурація server-only API base (`http://backend:8080` у Compose), proxy `/api` на тому самому origin, конфігурований публічний hostname й HTTPS. За потреби окремих origin — точний CORS allowlist із конфігурації. Прибрати дублювання URL у loaders; не використовувати `origin: true` як універсальне виправлення.

### 9. P1: збій БД або оновлення іконки помилково записує сервер offline

**Де:** `backend/src/jobs/servers.ts:24–69`.

Один `.catch()` охоплює і мережевий ping, і запис online, і update favicon. Якщо сервер відповів, але update іконки впав, код уже міг записати online, після чого записує offline. Якщо падає сама БД, повторний запис offline також відхилиться; зовнішнього обробника всього cron tick немає.

**Виправлення:** відокремити мережевий результат від persistence; offline створювати лише за невдалого ping. Помилки БД/іконки логувати як внутрішні, не підмінювати ними стан сервера. Визначити атомарність запису через transaction, де вона потрібна, і додати верхній try/catch для tick.

### 10. P2: некоректні та відсутні ID обробляються непослідовно

**Де:** `backend/src/routes/graph/get.ts:7`, `backend/src/routes/servers/get.ts`.

Graph приймає `12junk` як ID 12 через `parseInt`, а нечисловий ID може викликати Prisma error. Для відсутнього сервера граф повертає об'єкт без `id` та з порожніми даними замість 404, ще й читає статуси всіх серверів. Endpoint servers має `number`, а потрібен додатний integer. `reply.send(statuses)` після `return` у graph недосяжний.

**Виправлення:** спільна schema `integer`, `minimum: 1`, верхня межа для Prisma Int; `findUnique`; 400 для некоректного ID і 404 для відсутнього сервера. На frontend — явна обробка 404 і мережевих помилок замість приведення error-об'єктів до GraphServer.

### 11. P2: frontend має помилки типізації та моделі даних

Після build, який генерує `.svelte-kit`, `npm run check` усе ще повертає **6 errors, 6 warnings, 6 hints**. У root route `../$types` використано замість `./$types`; є помилки HTMLDialogElement. До генерації конфігурації було 45 errors — частина з них була наслідком відсутніх generated files, тому їх не слід рахувати як 45 незалежних дефектів.

У `frontend/src/lib/types.ts` nullable поля Prisma оголошено як завжди string; offline `onlineCount` оголошено 0, хоча API може повертати null. Сортування nullable/відсутніх значень дає NaN.

**Виправлення:** виправити route imports, узгодити DOM typings, запускати `svelte-kit sync` перед check; описати DTO за фактичною JSON-відповіддю, використовувати `onlineCount ?? 0`. Перевірка типів має бути окремим обов'язковим CI-кроком: успішний Vite build її не замінює.

### 12. P2: неправильні посилання й stale UI

**Де:** `frontend/src/lib/components/ServerCard.svelte`, `Modal.svelte`.

YouTube-кнопка веде на `discord.gg/${server.discord}`. Embed-modal рекурсивно створюється без `server_id`, тому вкладений iframe може отримати ID 0. `code`, markdown result і chart config обчислюються один раз; Svelte `{#each}` без ключа може повторно використати компонент після фільтрації, залишивши старий графік/опис/iframe біля іншого сервера.

**Виправлення:** правильний YouTube URL, передавати `server_id` у вкладений modal, keyed each `(server.id)`, реактивні derived values та update даних графіка. Валідувати `server.link` як HTTP(S) URL; для зовнішніх вкладок використовувати `_blank` із `rel="noopener noreferrer"`. Небезпечні URI в БД тут не перевірялися експлуатаційним тестом.

## Оптимізація та експлуатація

### 13. P2: N+1 HTTP-запитів на головній

**Де:** `frontend/src/routes/(root)/+page.ts:19`.

Після `/graph` frontend окремо отримує кожен `/servers/:id`, хоча вже є endpoint `/servers`. Перейти на два паралельні bulk-запити та з'єднання через Map або один агрегований endpoint. Додавати пагінацію/пошук, коли це потрібно обсягу даних. Повертати компактні графіки без іконок/описів у кожній точці.

### 14. P2: історія росте безмежно, вибірка графіка втрачає дані

**Де:** `backend/prisma/schema.prisma`, обидва graph routes.

Один сервер генерує 144 статуси на добу; 100 серверів — приблизно 5,26 млн записів на рік. Read-window 24 години не видаляє старі рядки. Фільтр `getMinutes() % 10 === 0` відкине опитування, завершене наступної хвилини, і не є коректною агрегацією. `setHours(-24)` також залежить від переходів літнього часу.

**Виправлення:** retention policy з пакетним очищенням, денні агрегати для довгої історії, індекси й backup/restore. Для ковзної доби — `Date.now() - 24 * 60 * 60 * 1000`; для графіка — всі точки або явна агрегація у часові buckets. Розрізняти `offline`, `unknown`, `stale` і показувати час останнього ping.

### 15. P2: cron не має контролю concurrency і життєвого циклу

**Де:** `backend/src/jobs/servers.ts:18`, `backend/src/index.ts`.

`Promise.all` запускає всі ping та записи одночасно. Кожна backend-репліка створить власний cron і дублюватиме опитування. Немає захисту від перекриття tick, збереженого handle для stop, SIGTERM cleanup чи Prisma disconnect.

**Виправлення:** обмежений пул опитування, окремий worker або один scheduler із lock, верхній обробник помилок, graceful shutdown. Для невеликої інсталяції SQLite достатня за контрольованих записів; перехід на PostgreSQL варто обґрунтувати навантаженням і кількістю writer, а не робити автоматично.

### 16. P2/P3: витоки listeners і важкий frontend

**Де:** `frontend/src/lib/highcharts.ts:9`, `ServerCard.svelte:128`.

Resize listener не видаляється при destroy і зберігає знищений chart; ручний `theme.subscribe` не відписується. Обробник resize використовує початковий config. Побудований shared chunk ServerCard — приблизно 437 KiB, gzip 152 KiB.

**Виправлення:** іменований resize handler + removeEventListener, unsubscribe на destroy, або стандартний reflow графіка. Перевірити lazy loading графіків і підсвічування коду modal; для невеликого sparkline оцінити легший SVG-компонент. Виміряти bundle і швидкість на мобільному до заміни бібліотеки.

### 17. P3: супровід і доступність

- CI: frozen install, Prisma generate, frontend sync/check/build, backend build, smoke tests API і чистих міграцій.
- Значущі тести: ID/404, кількість SQL-запитів у graph, online/offline при помилці БД, XSS sanitization, фільтрація карток і правильний embed ID.
- Health/readiness окремо для процесу та БД, метрики тривалості ping/черги/помилок, структуровані логи через Fastify logger.
- README: правильні переходи каталогів, env, seed, порти, proxy, спосіб production start і backup/restore. Зараз після роботи в backend інструкція пропонує `cd frontend`, хоча потрібен `../frontend`.
- Кнопки дій замість `href="#"`, клавіатурне керування modal, `lang="uk"`, дозволений zoom замість `user-scalable=no`, accessible labels для іконок.
- Автооновлення приблизно відповідно до циклу ping, зупинка polling у прихованій вкладці; спочатку polling, SSE лише за реальною потребою.

## Результати запуску й перевірок

| Перевірка | Результат |
|---|---|
| Середовище | Node 22.14.0, npm 10.9.2; наявні node_modules через pnpm |
| Backend `npm run build` | FAIL: TS2688, TS6046 |
| Backend `npm start` після спроби build | FAIL: `__dirname is not defined in ES module scope` |
| Prisma `server.count()` | FAIL: таблиці `main.Server` немає |
| Frontend `npm run build` | PASS, із accessibility та застарілими tooling warnings |
| Frontend `npm run check` після генерації конфігурації | FAIL: 6 errors, 6 warnings, 6 hints |
| Frontend adapter-node | Стартує на loopback |
| HTTP `/about` | 200 |
| HTTP `/api/servers` на frontend | 404 |
| Ізольована перевірка graph handlers із mock DB | 2 сервери → 2 однакові глобальні status queries; `12junk` → ID 12; відсутній сервер → `{data: []}` |
| Онлайн-аудити | JSON збережено; жоден автоматичний dependency fix не застосовано |

Перший HTTP probe блокувався sandbox (`EACCES`); повтор із дозволеним доступом підтвердив 200/404. Короткочасні процеси перевірки зупинено. Головну production-сторінку не перевіряли end-to-end: вона прив'язана до зовнішнього API; не підміняли її успіхом `/about`. Docker build не запускався: знайдені build/database/config блокери вже відтворені без зміни БД. Повноцінно працюючий застосунок у поточному стані не підтверджено.

## Рекомендований порядок робіт

1. Узгодити package manager/runtime/TypeScript, відновити чисту збірку та міграції SQLite, перевірити seed і persistence.
2. Прибрати `.env` з образу, налаштувати API base/proxy, оновити DOMPurify і залежності з перевіркою релевантних advisory.
3. Виправити graph queries, індекси, кеш і rate limit; відокремити ping errors від DB errors.
4. Виправити типи, ID/404, графіки, listeners, YouTube/embed і відображення stale/unknown.
5. Додати retention, CI, health checks, backup/restore і виміряти навантаження перед масштабуванням.
