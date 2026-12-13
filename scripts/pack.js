const { spawnSync } = require("node:child_process")
const { randomUUID } = require("node:crypto")
const { existsSync, mkdirSync, readdirSync, readFileSync, renameSync, rmdirSync, rmSync, unlinkSync, writeFileSync } = require("node:fs")
const path = require("node:path")
const { parseArgs } = require("node:util")

const ARCHES = ["x86", "x64", "ARM64"]
const XAML_MUI_FILES = new Set([
  "microsoft.ui.xaml.dll.mui",
  "microsoft.ui.xaml.phone.dll.mui",
])
const DEFAULT_CULTURES = new Set(["en-us", "zh-cn"])
const INSTALLER_CULTURES = [
  { culture: "zh-CN", suffix: "" },
  { culture: "en-US", suffix: "-en-US" },
]

function main() {
  const { values, positionals } = parseArgs({
    allowPositionals: true,
    options: {
      output: { type: "string" },
      portable: { type: "string" },
      languages: { type: "string" },
      version: { type: "string" },
      "self-contained": { type: "string" },
    },
  })
  const arch = positionals[0] ?? "x64"
  if (!ARCHES.includes(arch)) {
    console.error(`invalid arch: ${arch} (choose from ${ARCHES.map((name) => `'${name}'`).join(", ")})`)
    process.exit(2)
  }

  const ROOT = path.resolve(__dirname, "..")
  const installer = readFileSync(path.join(__dirname, "installer.wxs"), "utf8")
  const defaultVersion = installer.match(/<Package\b[^>]*?\bVersion="([^"]+)"/)?.[1]
  if (!defaultVersion) throw new Error("Could not read the WiX package version")

  let VERSION
  let BACKEND_VERSION
  if (values.version === undefined) {
    VERSION = defaultVersion
    BACKEND_VERSION = "0.0.0"
  } else {
    const raw = values.version.replace(/^v/, "")
    const match = raw.match(/^((?:0|[1-9]\d*)(?:\.(?:0|[1-9]\d*)){2,3})(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?$/)
    if (!match) {
      console.error(`invalid release version: ${values.version}`)
      process.exit(2)
    }
    const parts = match[1].split(".").map(Number)
    if (parts.length === 3) parts.push(0)
    if (parts[0] > 255 || parts[1] > 255 || parts.some((part, index) => index >= 2 && part > 65535)) {
      console.error(`release version is outside the MSI version range: ${values.version}`)
      process.exit(2)
    }
    VERSION = parts.join(".")
    BACKEND_VERSION = raw
  }

  const selfContained = values["self-contained"] !== "false"
  const LANGUAGES = values.languages !== undefined ? path.resolve(values.languages) : null
  if (LANGUAGES !== null && !selfContained) {
    throw new Error("language pack requires a self-contained publish")
  }
  const suffix = selfContained ? "" : "-lite"
  const PUBLISH = path.join(ROOT, "dist", "publish")
  const MSI = values.output !== undefined
    ? path.resolve(values.output)
    : values.portable === undefined && values.languages === undefined
      ? path.resolve(ROOT, "dist", "Installer", `genshin-cleaner-${VERSION}${suffix}-${arch}.msi`)
      : null
  const PORTABLE = values.portable !== undefined
    ? path.resolve(values.portable)
    : values.output === undefined && values.languages === undefined
      ? path.resolve(ROOT, "dist", "Portable", `genshin-cleaner-${VERSION}-portable${suffix}-${arch}.zip`)
      : null

  rmSync(PUBLISH, { recursive: true, force: true })
  run("dotnet", [
    "publish", path.join(ROOT, "UI", "genshin-cleanner-ui.csproj"),
    "-nologo", "-c", "Release",
    `-p:Version=${VERSION}`,
    `-p:Platform=${arch}`,
    `-p:RuntimeIdentifier=win-${arch.toLowerCase()}`,
    `-p:BackendVersion=${BACKEND_VERSION}`,
    "--self-contained", String(selfContained),
    `-p:WindowsAppSDKSelfContained=${selfContained}`,
    `-p:PublishAot=${selfContained}`,
    `-p:PublishDir=${PUBLISH}${path.sep}`,
  ])

  if (!existsSync(path.join(PUBLISH, "genshin-cleaner.pri"))) {
    throw new Error("Published WinUI resources are missing: genshin-cleaner.pri")
  }

  // keep debug symbols out of the shipped packages
  for (const file of readdirSync(PUBLISH, { recursive: true })) {
    if (file.toLowerCase().endsWith(".pdb")) rmSync(path.join(PUBLISH, file))
  }

  const xamlMui = collectXamlMui(PUBLISH)
  if (LANGUAGES !== null) {
    if (xamlMui.length === 0) throw new Error("Published WinUI XAML MUI files are missing")
    zipLanguages(xamlMui, PUBLISH, LANGUAGES)
  }
  splitXamlMui(PUBLISH, xamlMui)

  if (MSI !== null) {
    let replacements = 0
    const patched = installer.replace(/(<Package\b[^>]*?\bVersion=")[^"]+(")/, (whole, prefix, suffix) => {
      replacements += 1
      return `${prefix}${VERSION}${suffix}`
    })
    if (replacements !== 1) throw new Error("Could not set the WiX package version")
    const tempInstaller = path.join(ROOT, `.installer-${randomUUID()}.wxs`)
    writeFileSync(tempInstaller, patched, "utf8")
    try {
      for (const { culture, suffix } of INSTALLER_CULTURES) {
        const localization = path.join(__dirname, `installer.${culture}.wxl`)
        if (!existsSync(localization)) throw new Error(`Missing installer localization: ${localization}`)
        const output = localizedMsiPath(MSI, suffix)
        mkdirSync(path.dirname(output), { recursive: true })
        rmSync(output, { force: true })
        rmSync(path.join(path.dirname(output), `${path.basename(output, path.extname(output))}.wixpdb`), { force: true })
        run("wix", [
          "build", "-nologo", "-arch", arch.toLowerCase(), "-culture", culture,
          "-loc", localization,
          "-ext", "WixToolset.UI.wixext/7.0.1",
          "-d", `PUBLISH=${PUBLISH}`, "-o", output, tempInstaller,
        ], { cwd: ROOT })
        console.log(output)
      }
    } finally {
      unlinkSync(tempInstaller)
    }
  }

  if (PORTABLE !== null) {
    zipPublish(PUBLISH, PORTABLE)
    console.log(PORTABLE)
  }
}

function localizedMsiPath(msi, suffix) {
  if (!suffix) return msi
  const ext = path.extname(msi)
  const base = path.basename(msi, ext)
  const arch = base.match(/-(x86|x64|arm64)$/i)
  const localized = arch ? `${base.slice(0, arch.index)}${suffix}${arch[0]}` : `${base}${suffix}`
  return path.join(path.dirname(msi), `${localized}${ext}`)
}

function collectXamlMui(publish) {
  const files = []
  for (const entry of readdirSync(publish, { withFileTypes: true })) {
    if (!entry.isDirectory() || DEFAULT_CULTURES.has(entry.name.toLowerCase())) continue
    const dir = path.join(publish, entry.name)
    for (const file of readdirSync(dir, { withFileTypes: true })) {
      if (file.isFile() && XAML_MUI_FILES.has(file.name.toLowerCase())) {
        files.push(`${entry.name}/${file.name}`)
      }
    }
  }
  return files.sort()
}

function splitXamlMui(publish, files) {
  const candidates = new Set()
  for (const file of files) {
    const full = path.join(publish, ...file.split("/"))
    rmSync(full, { force: true })
    candidates.add(path.dirname(full))
  }
  for (const candidate of candidates) {
    let dir = candidate
    while (dir !== publish && existsSync(dir) && readdirSync(dir).length === 0) {
      rmdirSync(dir)
      dir = path.dirname(dir)
    }
  }
}

function zipLanguages(files, publish, zip) {
  mkdirSync(path.dirname(zip), { recursive: true })
  rmSync(zip, { force: true })
  run(tarExe(), ["-a", "-c", "-f", zip, ...files], { cwd: publish })
  console.log(zip)
}

function zipPublish(publish, zip) {
  const dir = path.dirname(zip)
  mkdirSync(dir, { recursive: true })
  rmSync(zip, { force: true })
  const staging = path.join(dir, "genshin-cleaner")
  rmSync(staging, { recursive: true, force: true })
  renameSync(publish, staging)
  try {
    run(tarExe(), ["-a", "-c", "-f", zip, "genshin-cleaner"], { cwd: dir })
  } finally {
    rmSync(staging, { recursive: true, force: true })
  }
}

function tarExe() {
  const exe = path.join(process.env.SystemRoot ?? "C:\\Windows", "System32", "tar.exe")
  if (!existsSync(exe)) throw new Error("System32 tar.exe is required to build the portable zip")
  return exe
}

function run(command, args, options = {}) {
  const result = spawnSync(command, args, { stdio: "inherit", ...options })
  if (result.error) throw result.error
  if (result.status !== 0) process.exit(result.status ?? 1)
}

try {
  main()
} catch (error) {
  console.error(error.message)
  process.exitCode = 1
}
