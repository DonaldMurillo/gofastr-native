package dev.gofastr.blockeditor;

import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.List;
import java.util.function.Consumer;

/**
 * Pure-Java Markdown codec, document validation, Enter-split editing helper,
 * and Go-owned save coordinator for {@code gofastr.blockeditor/v1}.
 *
 * <p>Contains zero Android framework dependencies so it compiles and runs
 * directly on the host JVM as well as against the Android SDK.
 */
final class BlockEditorCore {
    static final String CAPABILITY = "gofastr.blockeditor/v1";
    static final int MAX_ID_BYTES = 128;
    static final int MAX_MARKDOWN_BYTES = 1024 * 1024;
    static final int MAX_BLOCKS = 2000;

    private BlockEditorCore() {}

    interface Bridge {
        String save(String session, String title, String markdown);
        void cancel(String session);
    }

    interface SaveCallback {
        void onSavingChanged(boolean saving);
        void onFinished(boolean ok, String titleSnapshot, String markdownSnapshot);
    }

    static final class Block {
        String kind;
        String text;
        boolean checked;
        String language;

        Block(String kind, String text, boolean checked, String language) {
            this.kind = kind;
            this.text = text == null ? "" : text;
            this.checked = checked;
            this.language = language == null ? "" : language;
        }
    }

    static final class DocumentData {
        final String id;
        final String title;
        final String subtitle;
        final String badge;
        final String markdown;
        final boolean readOnly;
        final String placeholder;
        final String saveSession;

        DocumentData(
            String id,
            String title,
            String subtitle,
            String badge,
            String markdown,
            boolean readOnly,
            String placeholder,
            String saveSession
        ) {
            if (!isSafeToken(id)) {
                throw new IllegalArgumentException("Invalid blockeditor document id");
            }
            String md = markdown == null ? "" : markdown;
            if (md.getBytes(StandardCharsets.UTF_8).length > MAX_MARKDOWN_BYTES) {
                throw new IllegalArgumentException("Markdown exceeds maximum size");
            }
            if (!md.isEmpty() && parseMarkdown(md, MAX_BLOCKS + 1).size() > MAX_BLOCKS) {
                throw new IllegalArgumentException("Markdown exceeds maximum block count");
            }
            String session = saveSession == null ? "" : saveSession;
            if (!session.isEmpty() && !isValidSaveSession(session)) {
                throw new IllegalArgumentException("Invalid blockeditor saveSession");
            }
            this.id = id;
            this.title = title == null ? "" : title;
            this.subtitle = subtitle == null ? "" : subtitle;
            this.badge = badge == null ? "" : badge;
            this.markdown = md;
            this.readOnly = readOnly;
            this.placeholder = placeholder == null ? "" : placeholder;
            this.saveSession = session;
        }

        boolean canSave() {
            return !readOnly && !saveSession.isEmpty();
        }
    }

    static final class EnterEditResult {
        final boolean handled;
        final Block insertedBlock;
        final int focusIndex;
        final int cursorPosition;

        private EnterEditResult(boolean handled, Block insertedBlock, int focusIndex, int cursorPosition) {
            this.handled = handled;
            this.insertedBlock = insertedBlock;
            this.focusIndex = focusIndex;
            this.cursorPosition = cursorPosition;
        }

        static EnterEditResult notHandled() {
            return new EnterEditResult(false, null, -1, 0);
        }

        static EnterEditResult handled(Block insertedBlock, int focusIndex, int cursorPosition) {
            return new EnterEditResult(true, insertedBlock, focusIndex, cursorPosition);
        }
    }

    /**
     * Handles newly inserted text in a block editor. Only triggers an Enter
     * split when {@code insertCount > 0} and the newly inserted slice contains
     * {@code '\n'}, leaving pre-existing soft line breaks untouched. When the
     * document is already at {@link #MAX_BLOCKS}, replaces the newly inserted
     * newline with a space so no trailing text is ever dropped.
     */
    static EnterEditResult applyInsertedText(
        List<Block> blocks,
        int blockIndex,
        String fullText,
        int insertStart,
        int insertCount
    ) {
        if (blocks == null || blockIndex < 0 || blockIndex >= blocks.size() || fullText == null) {
            return EnterEditResult.notHandled();
        }
        Block block = blocks.get(blockIndex);
        if ("code".equals(block.kind) || insertCount <= 0) {
            return EnterEditResult.notHandled();
        }
        int start = Math.max(0, Math.min(insertStart, fullText.length()));
        int end = Math.max(start, Math.min(insertStart + insertCount, fullText.length()));
        int relNl = fullText.substring(start, end).indexOf('\n');
        if (relNl < 0) {
            return EnterEditResult.notHandled();
        }

        int nl = start + relNl;
        String before = fullText.substring(0, nl);
        String after = fullText.substring(nl + 1);
        if (before.isEmpty() && after.isEmpty() && !"paragraph".equals(block.kind)) {
            block.kind = "paragraph";
            block.text = "";
            block.checked = false;
            return EnterEditResult.handled(null, blockIndex, 0);
        }

        if (blocks.size() < MAX_BLOCKS) {
            block.text = before;
            String nextKind = isListKind(block.kind) ? block.kind : "paragraph";
            Block nextBlock = new Block(nextKind, after, false, "");
            blocks.add(blockIndex + 1, nextBlock);
            return EnterEditResult.handled(nextBlock, blockIndex + 1, 0);
        }

        String preserved = before + " " + after;
        block.text = preserved;
        return EnterEditResult.handled(null, blockIndex, before.length() + 1);
    }

    static boolean isSafeToken(String token) {
        if (token == null || token.isEmpty() || token.length() > MAX_ID_BYTES) {
            return false;
        }
        if (".".equals(token) || "..".equals(token)) {
            return false;
        }
        for (int i = 0; i < token.length(); i++) {
            char c = token.charAt(i);
            boolean ok = (c >= 'a' && c <= 'z')
                || (c >= 'A' && c <= 'Z')
                || (c >= '0' && c <= '9')
                || c == '-' || c == '_' || c == '.' || c == ':';
            if (!ok) {
                return false;
            }
        }
        return true;
    }

    static boolean isValidSaveSession(String session) {
        return session != null && session.startsWith("blk-") && session.length() > 4 && isSafeToken(session);
    }

    /** Parses compact Go save JSON {@code {"ok":true}} or {@code {"ok":false,"error":"..."}}. */
    static boolean parseSaveOk(String raw) {
        if (raw == null) return false;
        int len = raw.length();
        int i = skipWS(raw, 0);
        if (i >= len || raw.charAt(i) != '{') return false;
        i = skipWS(raw, i + 1);
        boolean foundOk = false;
        boolean okValue = false;
        while (i < len) {
            if (raw.charAt(i) == '}') {
                return foundOk && okValue && skipWS(raw, i + 1) == len;
            }
            if (raw.charAt(i) != '"') return false;
            int keyEnd = scanJSONStringEnd(raw, i);
            if (keyEnd < 0) return false;
            String key = raw.substring(i + 1, keyEnd);
            i = skipWS(raw, keyEnd + 1);
            if (i >= len || raw.charAt(i) != ':') return false;
            i = skipWS(raw, i + 1);
            if (i >= len) return false;

            if ("ok".equals(key)) {
                if (raw.startsWith("true", i)) {
                    foundOk = true;
                    okValue = true;
                    i += 4;
                } else if (raw.startsWith("false", i)) {
                    foundOk = true;
                    okValue = false;
                    i += 5;
                } else {
                    return false;
                }
            } else {
                i = skipJSONValue(raw, i);
                if (i < 0) return false;
            }
            i = skipWS(raw, i);
            if (i < len && raw.charAt(i) == ',') {
                i = skipWS(raw, i + 1);
            } else if (i < len && raw.charAt(i) == '}') {
                continue;
            } else {
                return false;
            }
        }
        return false;
    }

    private static int skipWS(String s, int i) {
        while (i < s.length()) {
            char c = s.charAt(i);
            if (c == ' ' || c == '\t' || c == '\n' || c == '\r') i++;
            else break;
        }
        return i;
    }

    private static int scanJSONStringEnd(String s, int openQuote) {
        int i = openQuote + 1;
        while (i < s.length()) {
            char c = s.charAt(i);
            if (c == '\\') {
                i += 2;
                continue;
            }
            if (c == '"') return i;
            i++;
        }
        return -1;
    }

    private static int skipJSONValue(String s, int i) {
        if (i >= s.length()) return -1;
        char c = s.charAt(i);
        if (c == '"') {
            int end = scanJSONStringEnd(s, i);
            return end < 0 ? -1 : end + 1;
        }
        if (s.startsWith("true", i)) return i + 4;
        if (s.startsWith("false", i)) return i + 5;
        if (s.startsWith("null", i)) return i + 4;
        if (c == '-' || (c >= '0' && c <= '9')) {
            int j = i + 1;
            while (j < s.length()) {
                char nc = s.charAt(j);
                if ((nc >= '0' && nc <= '9') || nc == '.' || nc == 'e' || nc == 'E' || nc == '+' || nc == '-') j++;
                else break;
            }
            return j;
        }
        return -1;
    }

    /** Generation-fenced save lifecycle coordinator shared by Android UI and JVM tests. */
    static final class SaveCoordinator {
        private final Bridge bridge;
        private final Consumer<Runnable> executor;
        private final Consumer<Runnable> mainPoster;

        private long generation = 0L;
        private boolean disposed = false;
        private boolean saving = false;
        private String activeSession = "";

        SaveCoordinator(Bridge bridge, Consumer<Runnable> executor, Consumer<Runnable> mainPoster) {
            this.bridge = bridge;
            this.executor = executor;
            this.mainPoster = mainPoster;
        }

        boolean isSaving() {
            return saving;
        }

        long generation() {
            return generation;
        }

        boolean startSave(
            boolean readOnly,
            String saveSession,
            String titleSnapshot,
            String markdownSnapshot,
            SaveCallback callback
        ) {
            if (disposed || readOnly || saving || !isValidSaveSession(saveSession) || bridge == null) {
                return false;
            }
            saving = true;
            activeSession = saveSession;
            final long expectedGen = generation;
            if (callback != null) {
                callback.onSavingChanged(true);
            }
            executor.accept(() -> {
                boolean ok;
                try {
                    String response = bridge.save(saveSession, titleSnapshot, markdownSnapshot);
                    ok = parseSaveOk(response);
                } catch (Exception ignored) {
                    ok = false;
                }
                final boolean success = ok;
                mainPoster.accept(() -> {
                    if (disposed || generation != expectedGen) {
                        return;
                    }
                    saving = false;
                    activeSession = "";
                    if (callback != null) {
                        callback.onSavingChanged(false);
                        callback.onFinished(success, titleSnapshot, markdownSnapshot);
                    }
                });
            });
            return true;
        }

        void cancelInFlightSave() {
            generation++;
            String sessionToCancel = activeSession;
            activeSession = "";
            saving = false;
            if (!sessionToCancel.isEmpty() && bridge != null) {
                try {
                    bridge.cancel(sessionToCancel);
                } catch (Exception ignored) {
                }
            }
        }

        void dispose() {
            disposed = true;
            cancelInFlightSave();
        }
    }

    // ---- Markdown Codec ----

    static List<Block> parseMarkdown(String raw) {
        return parseMarkdown(raw, MAX_BLOCKS);
    }

    static List<Block> parseMarkdown(String raw, int maxBlocks) {
        List<Block> blocks = new ArrayList<>();
        if (raw == null || raw.isEmpty()) {
            return blocks;
        }
        String normalized = raw.replace("\r\n", "\n").replace("\r", "\n");
        String[] lines = normalized.split("\n", -1);
        int i = 0;

        while (i < lines.length) {
            if (maxBlocks > 0 && blocks.size() >= maxBlocks) {
                break;
            }
            String line = lines[i];
            String trimmed = line.trim();
            if (trimmed.isEmpty()) {
                i++;
                continue;
            }

            int fenceLen = parseOpeningFenceLen(trimmed);
            if (fenceLen >= 3) {
                String lang = trimmed.substring(fenceLen).trim();
                StringBuilder code = new StringBuilder();
                i++;
                boolean first = true;
                while (i < lines.length) {
                    if (isClosingFence(lines[i].trim(), fenceLen)) {
                        i++;
                        break;
                    }
                    if (!first) code.append('\n');
                    code.append(lines[i]);
                    first = false;
                    i++;
                }
                blocks.add(new Block("code", code.toString(), false, lang));
                continue;
            }

            if (trimmed.equals("---") || trimmed.equals("***") || trimmed.equals("___")) {
                blocks.add(new Block("divider", "", false, ""));
                i++;
                continue;
            }

            if (trimmed.startsWith("### ")) {
                blocks.add(new Block("heading3", trimmed.substring(4), false, ""));
                i++;
                continue;
            }
            if (trimmed.equals("###")) {
                blocks.add(new Block("heading3", "", false, ""));
                i++;
                continue;
            }
            if (trimmed.startsWith("## ")) {
                blocks.add(new Block("heading2", trimmed.substring(3), false, ""));
                i++;
                continue;
            }
            if (trimmed.equals("##")) {
                blocks.add(new Block("heading2", "", false, ""));
                i++;
                continue;
            }
            if (trimmed.startsWith("# ")) {
                blocks.add(new Block("heading1", trimmed.substring(2), false, ""));
                i++;
                continue;
            }
            if (trimmed.equals("#")) {
                blocks.add(new Block("heading1", "", false, ""));
                i++;
                continue;
            }

            Block todo = parseTodo(trimmed);
            if (todo != null) {
                blocks.add(todo);
                i++;
                continue;
            }

            String bulletText = stripBulletPrefix(trimmed);
            if (bulletText != null) {
                blocks.add(new Block("bullet", bulletText, false, ""));
                i++;
                continue;
            }

            String numbered = stripNumberedPrefix(trimmed);
            if (numbered != null) {
                blocks.add(new Block("numbered", numbered, false, ""));
                i++;
                continue;
            }

            if (trimmed.startsWith(">")) {
                List<String> quoteLines = new ArrayList<>();
                while (i < lines.length) {
                    String qt = lines[i].trim();
                    if (qt.startsWith("> ")) {
                        quoteLines.add(qt.substring(2));
                        i++;
                    } else if (qt.equals(">")) {
                        quoteLines.add("");
                        i++;
                    } else if (qt.startsWith(">")) {
                        quoteLines.add(qt.substring(1));
                        i++;
                    } else {
                        break;
                    }
                }
                String calloutText = parseCallout(quoteLines);
                if (calloutText != null) {
                    blocks.add(new Block("callout", calloutText, false, ""));
                } else {
                    blocks.add(new Block("quote", joinLines(quoteLines), false, ""));
                }
                continue;
            }

            StringBuilder para = new StringBuilder(line);
            i++;
            while (i < lines.length) {
                String next = lines[i];
                String nt = next.trim();
                if (nt.isEmpty() || isBlockStarter(nt)) {
                    break;
                }
                para.append('\n').append(next);
                i++;
            }
            blocks.add(new Block("paragraph", para.toString(), false, ""));
        }
        return blocks;
    }

    static String renderMarkdown(List<Block> blocks) {
        List<String> kinds = new ArrayList<>();
        List<String> texts = new ArrayList<>();
        int numberCounter = 0;

        for (Block b : blocks) {
            if ("numbered".equals(b.kind)) {
                numberCounter++;
            } else {
                numberCounter = 0;
            }
            String rendered;
            switch (b.kind) {
                case "paragraph":
                    if (b.text.trim().isEmpty()) continue;
                    rendered = b.text;
                    break;
                case "heading1":
                    rendered = b.text.isEmpty() ? "#" : "# " + b.text;
                    break;
                case "heading2":
                    rendered = b.text.isEmpty() ? "##" : "## " + b.text;
                    break;
                case "heading3":
                    rendered = b.text.isEmpty() ? "###" : "### " + b.text;
                    break;
                case "todo": {
                    String prefix = b.checked ? "- [x]" : "- [ ]";
                    rendered = b.text.isEmpty() ? prefix : prefix + " " + b.text;
                    break;
                }
                case "bullet":
                    rendered = b.text.isEmpty() ? "-" : "- " + b.text;
                    break;
                case "numbered":
                    rendered = b.text.isEmpty() ? numberCounter + "." : numberCounter + ". " + b.text;
                    break;
                case "quote":
                    rendered = prefixLines(b.text, "> ", ">");
                    break;
                case "callout":
                    rendered = b.text.isEmpty() ? "> [!NOTE]" : "> [!NOTE]\n" + prefixLines(b.text, "> ", ">");
                    break;
                case "code": {
                    String fence = codeFence(b.text);
                    String open = b.language.isEmpty() ? fence : fence + b.language;
                    rendered = b.text.isEmpty() ? open + "\n" + fence : open + "\n" + b.text + "\n" + fence;
                    break;
                }
                case "divider":
                    rendered = "---";
                    break;
                default:
                    if (b.text.trim().isEmpty()) continue;
                    rendered = b.text;
                    break;
            }
            kinds.add(b.kind);
            texts.add(rendered);
        }

        StringBuilder out = new StringBuilder();
        for (int i = 0; i < texts.size(); i++) {
            if (i > 0) {
                String prev = kinds.get(i - 1);
                String cur = kinds.get(i);
                boolean compactList = isListKind(prev) && prev.equals(cur);
                out.append(compactList ? "\n" : "\n\n");
            }
            out.append(texts.get(i));
        }
        return out.toString().trim();
    }

    static boolean isListKind(String kind) {
        return "todo".equals(kind) || "bullet".equals(kind) || "numbered".equals(kind);
    }

    private static int parseOpeningFenceLen(String trimmed) {
        int count = 0;
        while (count < trimmed.length() && trimmed.charAt(count) == '`') {
            count++;
        }
        if (count < 3) return 0;
        if (trimmed.indexOf('`', count) >= 0) return 0;
        return count;
    }

    private static boolean isClosingFence(String trimmed, int openLen) {
        if (trimmed.length() < openLen) return false;
        for (int i = 0; i < trimmed.length(); i++) {
            if (trimmed.charAt(i) != '`') return false;
        }
        return true;
    }

    private static String codeFence(String text) {
        int maxRun = 0;
        int run = 0;
        for (int i = 0; i < text.length(); i++) {
            if (text.charAt(i) == '`') {
                run++;
                if (run > maxRun) maxRun = run;
            } else {
                run = 0;
            }
        }
        int len = Math.max(3, maxRun + 1);
        StringBuilder sb = new StringBuilder(len);
        for (int i = 0; i < len; i++) sb.append('`');
        return sb.toString();
    }

    private static Block parseTodo(String trimmed) {
        String[] checkedPrefixes = {"- [x] ", "- [X] ", "* [x] ", "* [X] "};
        for (String p : checkedPrefixes) {
            if (trimmed.startsWith(p)) return new Block("todo", trimmed.substring(p.length()), true, "");
        }
        String[] uncheckedPrefixes = {"- [ ] ", "* [ ] "};
        for (String p : uncheckedPrefixes) {
            if (trimmed.startsWith(p)) return new Block("todo", trimmed.substring(p.length()), false, "");
        }
        if (trimmed.equals("- [x]") || trimmed.equals("- [X]") || trimmed.equals("* [x]") || trimmed.equals("* [X]")) {
            return new Block("todo", "", true, "");
        }
        if (trimmed.equals("- [ ]") || trimmed.equals("* [ ]")) {
            return new Block("todo", "", false, "");
        }
        return null;
    }

    private static String stripBulletPrefix(String trimmed) {
        if (trimmed.startsWith("- ") || trimmed.startsWith("* ") || trimmed.startsWith("\u2022 ")) {
            return trimmed.substring(2);
        }
        if (trimmed.equals("-") || trimmed.equals("*") || trimmed.equals("\u2022")) {
            return "";
        }
        return null;
    }

    private static String stripNumberedPrefix(String trimmed) {
        int dot = trimmed.indexOf('.');
        if (dot <= 0) return null;
        for (int i = 0; i < dot; i++) {
            char c = trimmed.charAt(i);
            if (c < '0' || c > '9') return null;
        }
        if (dot + 1 == trimmed.length()) return "";
        if (trimmed.charAt(dot + 1) != ' ') return null;
        return trimmed.substring(dot + 2);
    }

    private static String parseCallout(List<String> lines) {
        if (lines.isEmpty()) return null;
        String first = lines.get(0).trim();
        String[] markers = {"[!NOTE]", "[!CALLOUT]", "[!TIP]", "[!INFO]", "[!IMPORTANT]", "[!WARNING]", "[!CAUTION]"};
        for (String marker : markers) {
            if (first.equals(marker)) {
                return joinLines(lines.subList(1, lines.size()));
            }
            if (first.startsWith(marker + " ")) {
                List<String> combined = new ArrayList<>();
                combined.add(first.substring(marker.length() + 1));
                combined.addAll(lines.subList(1, lines.size()));
                return joinLines(combined);
            }
        }
        return null;
    }

    private static boolean isBlockStarter(String trimmed) {
        return parseOpeningFenceLen(trimmed) >= 3
            || trimmed.equals("---") || trimmed.equals("***") || trimmed.equals("___")
            || trimmed.equals("#") || trimmed.equals("##") || trimmed.equals("###")
            || trimmed.startsWith("# ") || trimmed.startsWith("## ") || trimmed.startsWith("### ")
            || parseTodo(trimmed) != null
            || stripBulletPrefix(trimmed) != null
            || trimmed.startsWith(">")
            || stripNumberedPrefix(trimmed) != null;
    }

    private static String joinLines(List<String> lines) {
        StringBuilder sb = new StringBuilder();
        for (int i = 0; i < lines.size(); i++) {
            if (i > 0) sb.append('\n');
            sb.append(lines.get(i));
        }
        return sb.toString();
    }

    private static String prefixLines(String text, String nonEmptyPrefix, String emptyLine) {
        String[] parts = text.split("\n", -1);
        StringBuilder sb = new StringBuilder();
        for (int i = 0; i < parts.length; i++) {
            if (i > 0) sb.append('\n');
            sb.append(parts[i].isEmpty() ? emptyLine : nonEmptyPrefix + parts[i]);
        }
        return sb.toString();
    }
}
