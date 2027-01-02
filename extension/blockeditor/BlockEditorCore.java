package dev.gofastr.blockeditor;

import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collections;
import java.util.HashSet;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.Set;
import java.util.UUID;
import java.util.concurrent.atomic.AtomicLong;
import java.util.function.Consumer;
import java.util.regex.Matcher;
import java.util.regex.Pattern;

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
    static final int MAX_TRIGGERS = 8;
    static final int MAX_TRIGGER_LABEL_BYTES = 64;
    static final int MAX_TRIGGER_ITEMS = 250;
    static final int MAX_TOTAL_TRIGGER_ITEMS = 500;
    static final int MAX_TRIGGER_ITEM_LABEL_BYTES = 128;
    static final int MAX_TRIGGER_ITEM_SUBTITLE_BYTES = 160;
    static final int MAX_TRIGGER_ITEM_BADGE_BYTES = 32;
    static final int MAX_TRIGGER_ITEM_KEYWORDS_BYTES = 160;
    static final int MAX_INSERT_TEXT_BYTES = 1024;
    static final int MAX_TOKEN_LABEL_BYTES = 96;
    static final int MAX_TOOLBAR_ACTIONS = 8;
    static final int MAX_TOOLBAR_ACTION_LABEL_BYTES = 32;
    static final int MAX_TOOLBAR_ACTION_ICON_BYTES = 64;
    static final int MAX_PICTURE_ADDRESS_BYTES = 2048;
    static final int MAX_PICTURE_ALT_BYTES = 1024;
    static final int MAX_PICTURE_TITLE_BYTES = 1024;
    /** Either edge of a picture someone adds, and the bytes of its JPEG. */
    static final int MAX_PICTURE_UPLOAD_DIMENSION = 2048;
    static final int MAX_PICTURE_UPLOAD_BYTES = 4 * 1024 * 1024;
    /** A picked file is read only below this size. */
    static final int MAX_PICTURE_SOURCE_BYTES = 40 * 1024 * 1024;
    /** Either edge of a picture as it is decoded for the screen. */
    static final int MAX_PICTURE_SHOWN_DIMENSION = 2048;
    /** Pictures that load at once, and what stays in memory when off screen. */
    static final int MAX_PICTURE_LOADS = 4;
    static final int MAX_PICTURES_KEPT = 24;
    static final long MAX_PICTURE_BYTES_KEPT = 48L * 1024 * 1024;
    static final int MAX_TABLE_ROWS = 200;
    static final int MAX_TABLE_COLUMNS = 20;
    static final int MAX_TABLE_CELL_BYTES = 2048;

    private BlockEditorCore() {}

    interface Bridge {
        String save(String session, String revision, String title, String markdown);
        /** Saves the unsaved text of an editor that has closed. */
        String leave(String session, String revision, String title, String markdown);
        void cancel(String session);

        /**
         * Returns the bytes of a picture, a PNG, JPEG, GIF or WebP file. Throws with the
         * message "none" when the app serves no picture for the address.
         */
        default byte[] loadPicture(String session, String request, String address) throws Exception {
            throw new Exception("none");
        }

        /** Hands an added JPEG to the app and returns JSON with "ok", "address" and "alt". */
        default String uploadPicture(String session, String request, String name, byte[] data) {
            return "{\"ok\":false}";
        }

        /** Cancels the load or upload that request names. */
        default void cancelPicture(String session, String request) {}
    }

    interface SaveCallback {
        void onSavingChanged(boolean saving);
        void onFinished(boolean ok, String titleSnapshot, String markdownSnapshot, String revision);
    }

    /** A save of the last text of an editor that is closing. */
    static final class Leaving {
        final String session;
        final String revision;
        final String title;
        final String markdown;

        Leaving(String session, String revision, String title, String markdown) {
            this.session = session;
            this.revision = revision;
            this.title = title;
            this.markdown = markdown;
        }

        /** The number of the save, which its session ends with. */
        long number() {
            try {
                return Long.parseLong(session.substring(session.lastIndexOf('.') + 1));
            } catch (NumberFormatException ignored) {
                return 0L;
            }
        }

        /** Both were sent for one revision of one editor. */
        boolean sameBase(Leaving other) {
            return base().equals(other.base());
        }

        private String base() {
            return session.substring(0, Math.max(0, session.lastIndexOf('.')));
        }
    }

    /** What the editors of a document leave behind when they close. Shared with the worker that saves. */
    static final class Memory {
        /** An open editor gets a document from before a save only shortly after it. */
        private static final long LATE_MILLIS = 10000L;
        private static final Map<String, Memory> ALL = new LinkedHashMap<String, Memory>() {
            @Override
            protected boolean removeEldestEntry(Map.Entry<String, Memory> eldest) {
                return size() > 64;
            }
        };
        private final Set<String> past = new HashSet<>();
        private Leaving latest = null;
        private long savedAt = 0L;
        private Leaving left = null;

        static Memory of(DocumentData doc) {
            synchronized (ALL) {
                return ALL.computeIfAbsent(doc.saveSession + " " + doc.id, key -> new Memory());
            }
        }

        /**
         * Records that a save replaced the text of its revision. An earlier save
         * can end after a later one, which stays the latest. Go stores the saves
         * of one base in order, so the earlier text is older then.
         */
        synchronized void saved(Leaving text, String stored) {
            if (stored.isEmpty() || text.revision.isEmpty() || stored.equals(text.revision)) return;
            if (latest != null && text.number() < latest.number()) {
                past.add(text.revision);
                if (text.sameBase(latest)) past.add(stored);
                past.remove(latest.revision);
                return;
            }
            past.add(text.revision);
            if (latest != null) past.add(latest.revision);
            past.remove(stored);
            latest = new Leaving(text.session, stored, text.title, text.markdown);
            savedAt = System.nanoTime();
        }

        /** A document the app read before the last save, as that save left it. */
        synchronized DocumentData current(DocumentData doc, boolean opening) {
            if (latest == null || doc.draft != null || !past.contains(doc.revision)) return doc;
            if (!opening && System.nanoTime() - savedAt > LATE_MILLIS * 1000000L) return doc;
            return new DocumentData(doc.id, latest.title, doc.subtitle, doc.badge, latest.markdown, doc.readOnly, doc.placeholder,
                doc.saveSession, latest.revision, doc.autoSave, doc.hideSaveButton, doc.chromeOnFocus, null, doc.tokens, doc.triggers, doc.toolbarActions, doc.pictureSession);
        }

        synchronized void leave(Leaving text) {
            left = text;
        }

        /** The app has the text: it was stored, or the handler got it. */
        synchronized void settled(Leaving text) {
            if (left == text) left = null;
        }

        /** Hands the last text that no handler has got to the editor that opens now. */
        synchronized Leaving take() {
            Leaving text = left;
            left = null;
            return text;
        }
    }

    /** The text the editor last loaded or saved, and the revision it belongs to. */
    static final class TextBase {
        private static final AtomicLong SAVES = new AtomicLong();
        String title = "";
        String markdown = "";
        String revision = "";
        /** Names this editor and revision to Go, which knows what became of the saves from there. */
        String id = newID();
        /** The revision before the last save, until the app has sent the saved text. */
        private String olderRevision = null;
        /** Titles and texts whose save has not been confirmed. */
        private final List<String[]> tried = new ArrayList<>();
        /** The editor opened with a draft, which may start from an older text than the one beside it. */
        private boolean restored = false;
        /** The last save failed, but its text may have been stored. */
        private boolean failing = false;
        /** Newer text arrived while this one was being changed. */
        boolean waiting = false;
        private String waitingRevision = "";
        private boolean saving = false;
        /** The revision the app last sent during this save, or null. */
        private String sent = null;

        private static String newID() {
            return UUID.randomUUID().toString();
        }

        /** The ID and the number of a save. The number grows with every save, so that Go can refuse one that arrives late. */
        String saveID() {
            return id + "." + SAVES.incrementAndGet();
        }

        /** Whether the text differs from the stored one, or may do so after a failed save. */
        boolean isDirty(String title, String markdown) {
            return (failing && !waiting) || !title.trim().equals(this.title.trim()) || !markdown.equals(this.markdown);
        }

        void set(String title, String markdown, String revision) {
            this.title = title;
            this.markdown = markdown;
            startFrom(revision);
            olderRevision = null;
            restored = false;
            waiting = false;
        }

        /** Starts from another revision, one that no save of this editor has used. */
        private void startFrom(String revision) {
            if (revision.equals(this.revision)) return;
            olderRevision = this.revision;
            this.revision = revision;
            id = newID();
            tried.clear();
            failing = false;
        }

        /** Loads the text of a document that opens. */
        void open(String title, String markdown, String revision) {
            set(title, markdown, revision);
            id = newID();
            tried.clear();
            failing = false;
        }

        /** The editor shows a draft instead of the text it loaded. */
        void restored() {
            restored = true;
        }

        /** The editor goes on with the last text of an earlier one, which may still be saving it. */
        void takeOver(Leaving text) {
            waiting = !revision.isEmpty() && !revision.equals(text.revision);
            waitingRevision = revision;
            startFrom(text.revision);
            String[] parts = text.session.split("\\.");
            if (parts.length > 1) id = parts[1];
            tried.add(new String[]{text.title, text.markdown});
            restored = true;
            failing = true;
        }

        private boolean wasTried(String title, String markdown) {
            for (String[] text : tried) {
                if (title.trim().equals(text[0].trim()) && markdown.equals(text[1])) return true;
            }
            return false;
        }

        /** Offers the text sent by the app. Returns true when the editor must show it. */
        boolean offer(String title, String markdown, String revision, String currentTitle, String currentMarkdown, boolean held) {
            if (held && saving) {
                sent = revision;
                return false;
            }
            boolean stored = title.trim().equals(this.title.trim()) && markdown.equals(this.markdown);
            boolean known = (title.equals(this.title) && markdown.equals(this.markdown)
                    && !(restored && isDirty(currentTitle, currentMarkdown)))
                || (title.equals(currentTitle) && markdown.equals(currentMarkdown)) || wasTried(title, markdown);
            if (held && !known) {
                waiting = !revision.isEmpty() && !revision.equals(this.revision);
                waitingRevision = revision;
                if (!waiting && !stored) {
                    if (!revision.isEmpty() && olderRevision != null) {
                        // The app stored something else than the text it confirmed. Go back
                        // to the revision before, so the next save cannot replace it.
                        waiting = true;
                        startFrom(olderRevision);
                    } else if (revision.isEmpty() && this.revision.isEmpty() && failing) {
                        waiting = true;
                    }
                }
                return false;
            }
            boolean current = title.trim().equals(currentTitle.trim()) && markdown.equals(currentMarkdown);
            if (!known || (current && !stored)) failing = false;
            set(title, markdown, revision);
            return !known;
        }

        /** Text the app sends from here on is judged once the save has ended. */
        void saving() {
            saving = true;
            sent = null;
        }

        void saving(String title, String markdown) {
            saving();
            if (wasTried(title, markdown)) return;
            if (tried.size() == 8) tried.remove(0);
            tried.add(new String[]{title, markdown});
        }

        void failed() {
            failing = true;
        }

        /**
         * Records a finished save. Returns true when the app sent another
         * revision meanwhile, and its text must be offered again. Text that was
         * already waiting when the save started is replaced by the save.
         */
        boolean saved(String title, String markdown, String revision) {
            boolean again = stopSaving() && !sent.isEmpty() && !sent.equals(this.revision)
                && !sent.equals(revision) && !(waiting && sent.equals(waitingRevision));
            String before = this.revision;
            set(title, markdown, revision.isEmpty() ? this.revision : revision);
            if (!before.equals(this.revision)) olderRevision = before;
            tried.clear();
            failing = false;
            return again;
        }

        /** Ends a save that stored nothing. Returns true when the app's text must be offered again. */
        boolean stopSaving() {
            boolean offered = saving && sent != null;
            saving = false;
            return offered;
        }

        /** Returns next with every unchanged block replaced by the one already shown. */
        static List<Block> keep(List<Block> old, List<Block> next) {
            List<Block> oldStored = stored(old);
            List<Block> nextStored = stored(next);
            List<Block> out = new ArrayList<>(next);
            int start = 0;
            int oldEnd = old.size();
            int end = next.size();
            while (start < oldEnd && start < end && oldStored.get(start).matches(nextStored.get(start))) {
                out.set(start, old.get(start));
                start++;
            }
            while (oldEnd > start && end > start && oldStored.get(oldEnd - 1).matches(nextStored.get(end - 1))) {
                out.set(--end, old.get(--oldEnd));
            }
            int from = start;
            for (int i = start; i < end; i++) {
                for (int j = from; j < oldEnd; j++) {
                    if (!oldStored.get(j).matches(nextStored.get(i))) continue;
                    out.set(i, old.get(j));
                    from = j + 1;
                    break;
                }
            }
            return out;
        }

        private static List<Block> stored(List<Block> blocks) {
            List<Block> out = new ArrayList<>();
            for (Block b : blocks) out.add(new Block(b.kind, b.storedText(), b.checked, b.language));
            return out;
        }

        /**
         * Also keeps what a save drops from the block someone types in: the
         * spaces and line breaks around its text, or that the paragraph is
         * still empty. It is dropped after all where it would change the
         * stored text. When the block is gone, an empty paragraph takes what
         * is typed next.
         */
        static List<Block> keep(List<Block> old, List<Block> next, int typing) {
            List<Block> out = keepTyped(old, next, typing);
            return renderMarkdown(out).equals(renderMarkdown(next)) ? out : keep(old, next);
        }

        private static List<Block> keepTyped(List<Block> old, List<Block> next, int typing) {
            List<Block> out = keep(old, next);
            if (typing < 0 || typing >= old.size()) return out;
            Block mine = old.get(typing);
            if (out.contains(mine)) return out;
            if (isEmptyParagraph(mine)) {
                return old.size() > 1 ? withEmpty(out, placeBelow(typing, old, out), mine) : out;
            }
            int to = changed(typing, old, out);
            if (to < 0 && !mine.text.trim().isEmpty()) {
                return withEmpty(out, placeBelow(typing, old, out), new Block("paragraph", "", false, ""));
            }
            if (to >= 0 && !"code".equals(mine.kind) && !"code".equals(out.get(to).kind)) {
                Block newer = out.get(to);
                out.set(to, new Block(newer.kind, withTypedSpaces(newer.text, mine), newer.checked, newer.language));
            }
            return out;
        }

        /** Puts an empty paragraph at an index of blocks, or below it where that would change the stored text. */
        private static List<Block> withEmpty(List<Block> blocks, int index, Block empty) {
            if (blocks.size() >= MAX_BLOCKS) return blocks;
            String stored = renderMarkdown(blocks);
            for (int at = index; at <= blocks.size(); at++) {
                List<Block> out = new ArrayList<>(blocks);
                out.add(at, empty);
                if (renderMarkdown(out).equals(stored)) return out;
            }
            return blocks;
        }

        /**
         * Where a is in b, when b is a with whole words added on both sides, or
         * -1. Also -1 when that is a guess: a is there twice, or is a small part
         * of b.
         */
        private static int placeIn(String b, String a) {
            int at = a.isEmpty() || 3 * a.length() < b.length() ? -1 : b.indexOf(a);
            return at < 0 || b.indexOf(a, at + 1) >= 0 || joins(b, at - 1) || joins(b, at + a.length()) ? -1 : at;
        }

        /** Whether the character at an index can be part of a word. Any letter outside ASCII counts. */
        private static boolean joins(String s, int at) {
            if (at < 0 || at >= s.length()) return false;
            char c = s.charAt(at);
            return c >= '0' && c <= '9' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c == '_' || c == '\'' || c >= 0x80;
        }

        /** How many characters two texts share at their start and end, or 0 when that is too few to be the same text. */
        private static int sharedEnds(String a, String b) {
            int shared = Math.min(a.length(), b.length());
            int start = 0;
            while (start < shared && a.charAt(start) == b.charAt(start)) start++;
            int end = 0;
            while (end < shared - start && a.charAt(a.length() - 1 - end) == b.charAt(b.length() - 1 - end)) end++;
            return 2 * (start + end) >= shared ? start + end : 0;
        }

        private static int likeness(String a, String b) {
            int ends = sharedEnds(a, b);
            if (ends > 0) return ends;
            return placeIn(b, a) >= 0 || placeIn(a, b) >= 0 ? Math.min(a.length(), b.length()) : 0;
        }

        /** The new block whose text is most like the one at index, or -1. */
        private static int changed(int index, List<Block> old, List<Block> next) {
            String text = old.get(index).storedText();
            int best = 0;
            int found = -1;
            for (int at = 0; at < next.size(); at++) {
                Block block = next.get(at);
                if (!takesText(block.kind) || old.contains(block)) continue;
                int like = likeness(text, block.storedText());
                if (like > best || (like == best && like > 0 && Math.abs(at - index) < Math.abs(found - index))) {
                    best = like;
                    found = at;
                }
            }
            return found;
        }

        /** Where an old block goes in next, below what was above it and above what was below it. */
        private static int placeBelow(int index, List<Block> old, List<Block> next) {
            if (index == 0) return 0;
            int above = next.indexOf(old.get(index - 1));
            if (above >= 0) return above + 1;
            int low = 0;
            int high = next.size();
            for (int i = 0; i < index; i++) low = Math.max(low, next.indexOf(old.get(i)) + 1);
            for (int i = old.size() - 1; i > index; i--) {
                int at = next.indexOf(old.get(i));
                if (at >= 0) high = at;
            }
            return Math.min(high, Math.max(low, follow(index - 1, old, next) + 1));
        }

        private static boolean isEmptyParagraph(Block block) {
            return "paragraph".equals(block.kind) && block.text.trim().isEmpty();
        }

        /** Puts the spaces and line breaks around mine around text, unless it has its own. */
        static String withOuterSpaces(String text, String mine) {
            String words = mine.trim();
            String own = text.trim();
            if (words.isEmpty() || own.isEmpty()) return text;
            int at = mine.indexOf(words);
            return (text.startsWith(own) ? mine.substring(0, at) : "") + text
                + (text.endsWith(own) ? mine.substring(at + words.length()) : "");
        }

        /** Puts the spaces a save drops from mine back into text. A quote drops them at the end of every line. */
        static String withTypedSpaces(String text, Block mine) {
            if (!"quote".equals(mine.kind) && !"callout".equals(mine.kind)) return withOuterSpaces(text, mine.text);
            String stored = mine.storedText();
            if (stored.equals(mine.text)) return text;
            String[] kept = stored.split("\n", -1);
            String[] typed = mine.text.split("\n", -1);
            String[] lines = text.split("\n", -1);
            Follower follower = new Follower(stored, text);
            // Where each line ends in the old text and in the new one.
            int end = -1;
            int at = 0;
            int lineEnd = lines[0].length();
            for (int i = 0; i < typed.length; i++) {
                end += kept[i].length() + 1;
                if (typed[i].equals(kept[i])) continue;
                int to = follower.follow(end);
                while (lineEnd < to) lineEnd += lines[++at].length() + 1;
                boolean spaced = !lines[at].isEmpty() && Character.isWhitespace(lines[at].charAt(lines[at].length() - 1));
                if (kept[i].isEmpty() == lines[at].isEmpty() && !spaced) lines[at] += typed[i].substring(kept[i].length());
            }
            return String.join("\n", lines);
        }

        /** Returns where the block at index went, or the closest block that takes text, or -1. */
        static int follow(int index, List<Block> old, List<Block> next) {
            if (index < 0 || index >= old.size()) return -1;
            if (!next.contains(old.get(index))) {
                int changed = changed(index, old, next);
                if (changed >= 0) return changed;
                for (int at = 0; at < next.size(); at++) {
                    if (isEmptyParagraph(next.get(at)) && !old.contains(next.get(at))) return at;
                }
            }
            int target = index;
            for (int i = index; i >= 0; i--) {
                int at = next.indexOf(old.get(i));
                if (at >= 0) {
                    target = at + index - i;
                    break;
                }
            }
            target = Math.min(target, next.size() - 1);
            for (int d = 0; d < next.size(); d++) {
                for (int at : new int[]{target - d, target + d}) {
                    if (at >= 0 && at < next.size() && takesText(next.get(at).kind)) return at;
                }
            }
            return -1;
        }

        /** Whether at is between the two halves of a character such as an emoji. */
        private static boolean splits(String text, int at) {
            return at > 0 && at < text.length() && Character.isSurrogatePair(text.charAt(at - 1), text.charAt(at));
        }

        /** Where an offset in a text is after the text around it changed. */
        static int follow(int offset, String old, String next) {
            return new Follower(old, next).follow(offset);
        }

        /** Tells where offsets in a text are after the text around them changed. */
        private static final class Follower {
            private final String old;
            private final String next;
            private final int start;
            private final int end;
            /** Where the shorter text is in old and in next when it is whole in both, or -1. */
            private int from = -1;
            private int to = -1;
            private int length;

            Follower(String old, String next) {
                this.old = old;
                this.next = next;
                String was = old.trim();
                String now = next.trim();
                if (sharedEnds(was, now) == 0) {
                    int added = placeIn(now, was);
                    int removed = added < 0 ? placeIn(was, now) : -1;
                    if (added >= 0 || removed >= 0) {
                        from = old.indexOf(was) + Math.max(0, removed);
                        to = next.indexOf(now) + Math.max(0, added);
                        length = Math.min(was.length(), now.length());
                    }
                }
                int shared = Math.min(old.length(), next.length());
                int same = 0;
                while (same < shared && old.charAt(same) == next.charAt(same)) same++;
                start = splits(old, same) || splits(next, same) ? same - 1 : same;
                same = 0;
                while (same < shared - start && old.charAt(old.length() - 1 - same) == next.charAt(next.length() - 1 - same)) same++;
                end = splits(old, old.length() - same) || splits(next, next.length() - same) ? same - 1 : same;
            }

            int follow(int offset) {
                if (to >= 0) {
                    int place = to + Math.max(0, Math.min(offset - from, length));
                    boolean spaced = place < next.length() && Character.isWhitespace(next.charAt(place));
                    return offset - from > length && spaced ? place + 1 : place;
                }
                if (offset <= start) return offset;
                int at = offset >= old.length() - end ? Math.max(0, offset + next.length() - old.length()) : Math.min(offset, next.length() - end);
                return splits(next, at) ? at - 1 : at;
            }
        }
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

        /** Returns the text without the spaces that reading it back would drop. */
        String storedText() {
            if ("code".equals(kind)) return text;
            if (!"quote".equals(kind) && !"callout".equals(kind)) return text.trim();
            String[] lines = text.split("\n", -1);
            for (int i = 0; i < lines.length; i++) lines[i] = lines[i].replaceAll("\\s+$", "");
            return String.join("\n", lines);
        }

        boolean matches(Block other) {
            return kind.equals(other.kind) && text.equals(other.text)
                && checked == other.checked && language.equals(other.language);
        }
    }

    static final class TriggerItem {
        final String id;
        final String label;
        final String subtitle;
        final String badge;
        final String tint;
        final String keywords;
        final String insertText;
        final String tokenLabel;
        final String event;

        TriggerItem(
            String id,
            String label,
            String subtitle,
            String badge,
            String tint,
            String keywords,
            String insertText,
            String tokenLabel,
            String event
        ) {
            this.id = id == null ? "" : id;
            this.label = label == null ? "" : label;
            this.subtitle = subtitle == null ? "" : subtitle;
            this.badge = badge == null ? "" : badge;
            this.tint = tint == null ? "" : tint;
            this.keywords = keywords == null ? "" : keywords;
            this.insertText = insertText == null ? "" : insertText;
            this.tokenLabel = tokenLabel == null ? "" : tokenLabel;
            this.event = event == null ? "" : event;
        }
    }

    static final class Trigger {
        final String prefix;
        final String label;
        final String presentation;
        final String event;
        final List<TriggerItem> items;

        Trigger(String prefix, String label, String presentation, String event, List<TriggerItem> items) {
            this.prefix = prefix == null ? "" : prefix;
            this.label = label == null ? "" : label;
            this.presentation = presentation == null ? "" : presentation;
            this.event = event == null ? "" : event;
            this.items = items == null ? Collections.emptyList() : Collections.unmodifiableList(new ArrayList<>(items));
        }

        String resolvedPresentation() {
            return presentation.isEmpty() ? "popover" : presentation;
        }
    }

    static final class ToolbarAction {
        final String id;
        final String label;
        final String icon;
        final String triggerPrefix;
        final String insertText;
        final String event;

        ToolbarAction(String id, String label, String icon, String triggerPrefix, String insertText, String event) {
            this.id = id == null ? "" : id;
            this.label = label == null ? "" : label;
            this.icon = icon == null ? "" : icon;
            this.triggerPrefix = triggerPrefix == null ? "" : triggerPrefix;
            this.insertText = insertText == null ? "" : insertText;
            this.event = event == null ? "" : event;
        }
    }

    static final class TriggerMatch {
        final Trigger trigger;
        final String prefix;
        final String query;
        final int start;
        final int end;

        TriggerMatch(Trigger trigger, String prefix, String query, int start, int end) {
            this.trigger = trigger;
            this.prefix = prefix;
            this.query = query;
            this.start = start;
            this.end = end;
        }
    }

    /** Unsaved text a new editor opens with. */
    static final class Draft {
        final String title;
        final String markdown;

        Draft(String title, String markdown) {
            this.title = title == null ? "" : title;
            this.markdown = checkedMarkdown(markdown);
        }
    }

    private static String checkedMarkdown(String markdown) {
        String md = markdown == null ? "" : markdown;
        if (md.getBytes(StandardCharsets.UTF_8).length > MAX_MARKDOWN_BYTES) {
            throw new IllegalArgumentException("Markdown exceeds maximum size");
        }
        if (!md.isEmpty() && parseMarkdown(md, MAX_BLOCKS + 1).size() > MAX_BLOCKS) {
            throw new IllegalArgumentException("Markdown exceeds maximum block count");
        }
        return md;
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
        final String revision;
        final boolean autoSave;
        final boolean hideSaveButton;
        final boolean chromeOnFocus;
        final Draft draft;
        final List<Token> tokens;
        final List<Trigger> triggers;
        final List<ToolbarAction> toolbarActions;
        /** The token of the Go picture session, or "". */
        final String pictureSession;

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
            this(id, title, subtitle, badge, markdown, readOnly, placeholder, saveSession, "", false, null, null, null, null);
        }

        DocumentData(
            String id,
            String title,
            String subtitle,
            String badge,
            String markdown,
            boolean readOnly,
            String placeholder,
            String saveSession,
            String revision,
            boolean autoSave,
            Draft draft,
            List<Token> tokens,
            List<Trigger> triggers,
            List<ToolbarAction> toolbarActions
        ) {
            this(id, title, subtitle, badge, markdown, readOnly, placeholder, saveSession, revision, autoSave, draft, tokens, triggers, toolbarActions, "");
        }

        DocumentData(
            String id,
            String title,
            String subtitle,
            String badge,
            String markdown,
            boolean readOnly,
            String placeholder,
            String saveSession,
            String revision,
            boolean autoSave,
            Draft draft,
            List<Token> tokens,
            List<Trigger> triggers,
            List<ToolbarAction> toolbarActions,
            String pictureSession
        ) {
            this(id, title, subtitle, badge, markdown, readOnly, placeholder, saveSession, revision, autoSave, false, draft, tokens, triggers, toolbarActions, pictureSession);
        }

        DocumentData(
            String id,
            String title,
            String subtitle,
            String badge,
            String markdown,
            boolean readOnly,
            String placeholder,
            String saveSession,
            String revision,
            boolean autoSave,
            boolean hideSaveButton,
            Draft draft,
            List<Token> tokens,
            List<Trigger> triggers,
            List<ToolbarAction> toolbarActions,
            String pictureSession
        ) {
            this(id, title, subtitle, badge, markdown, readOnly, placeholder, saveSession, revision, autoSave, hideSaveButton, false, draft, tokens, triggers, toolbarActions, pictureSession);
        }

        DocumentData(
            String id,
            String title,
            String subtitle,
            String badge,
            String markdown,
            boolean readOnly,
            String placeholder,
            String saveSession,
            String revision,
            boolean autoSave,
            boolean hideSaveButton,
            boolean chromeOnFocus,
            Draft draft,
            List<Token> tokens,
            List<Trigger> triggers,
            List<ToolbarAction> toolbarActions,
            String pictureSession
        ) {
            if (!isSafeToken(id)) {
                throw new IllegalArgumentException("Invalid blockeditor document id");
            }
            String md = checkedMarkdown(markdown);
            String session = saveSession == null ? "" : saveSession;
            if (!session.isEmpty() && !isValidSaveSession(session)) {
                throw new IllegalArgumentException("Invalid blockeditor saveSession");
            }
            String rev = revision == null ? "" : revision;
            if (!rev.isEmpty() && !isSafeToken(rev)) {
                throw new IllegalArgumentException("Invalid blockeditor revision");
            }
            List<Trigger> safeTriggers = triggers == null ? Collections.emptyList() : Collections.unmodifiableList(new ArrayList<>(triggers));
            Set<String> declaredPrefixes = validateTriggers(safeTriggers);
            List<ToolbarAction> safeToolbarActions = toolbarActions == null ? Collections.emptyList() : Collections.unmodifiableList(new ArrayList<>(toolbarActions));
            validateToolbarActions(safeToolbarActions, declaredPrefixes);

            this.id = id;
            this.title = title == null ? "" : title;
            this.subtitle = subtitle == null ? "" : subtitle;
            this.badge = badge == null ? "" : badge;
            this.markdown = md;
            this.readOnly = readOnly;
            this.placeholder = placeholder == null ? "" : placeholder;
            this.saveSession = session;
            this.revision = rev;
            this.autoSave = autoSave;
            this.hideSaveButton = hideSaveButton;
            this.chromeOnFocus = chromeOnFocus;
            this.draft = draft;
            this.tokens = tokens == null ? Collections.emptyList() : tokens;
            this.triggers = safeTriggers;
            this.toolbarActions = safeToolbarActions;
            this.pictureSession = pictureSession == null ? "" : pictureSession;
            if (!this.pictureSession.isEmpty() && !isValidPictureSession(this.pictureSession)) {
                throw new IllegalArgumentException("Invalid blockeditor pictureSession");
            }
        }

        /** Whether people may add pictures: the session has an uploader. */
        boolean canAddPictures() {
            return !readOnly && pictureSession.startsWith("blu-");
        }

        boolean canSave() {
            return !readOnly && !saveSession.isEmpty();
        }

        boolean savesItself() {
            return autoSave && canSave();
        }
    }

    private static Set<String> validateTriggers(List<Trigger> triggers) {
        if (triggers.size() > MAX_TRIGGERS) {
            throw new IllegalArgumentException("Too many blockeditor triggers");
        }
        Set<String> seenPrefixes = new HashSet<>();
        int totalItems = 0;
        for (Trigger trig : triggers) {
            if (trig == null || !isValidTriggerPrefix(trig.prefix) || !seenPrefixes.add(trig.prefix)) {
                throw new IllegalArgumentException("Invalid or duplicate blockeditor trigger prefix");
            }
            if (utf8Len(trig.label) > MAX_TRIGGER_LABEL_BYTES) {
                throw new IllegalArgumentException("Invalid blockeditor trigger label");
            }
            String pres = trig.resolvedPresentation();
            if (!"popover".equals(pres) && !"sheet".equals(pres) && !"action".equals(pres)) {
                throw new IllegalArgumentException("Unsupported blockeditor trigger presentation");
            }
            if (!trig.event.isEmpty() && !isSafeToken(trig.event)) {
                throw new IllegalArgumentException("Invalid blockeditor trigger event");
            }
            if ("action".equals(pres) && trig.event.isEmpty()) {
                throw new IllegalArgumentException("Action trigger requires event");
            }
            if (trig.items.size() > MAX_TRIGGER_ITEMS) {
                throw new IllegalArgumentException("Too many trigger items");
            }
            totalItems += trig.items.size();
            if (totalItems > MAX_TOTAL_TRIGGER_ITEMS) {
                throw new IllegalArgumentException("Too many total trigger items");
            }
            Set<String> seenItems = new HashSet<>();
            for (TriggerItem item : trig.items) {
                if (item == null || !isSafeToken(item.id) || !seenItems.add(item.id)) {
                    throw new IllegalArgumentException("Invalid or duplicate trigger item id");
                }
                if (item.label.trim().isEmpty() || utf8Len(item.label) > MAX_TRIGGER_ITEM_LABEL_BYTES) {
                    throw new IllegalArgumentException("Invalid trigger item label");
                }
                if (utf8Len(item.subtitle) > MAX_TRIGGER_ITEM_SUBTITLE_BYTES) {
                    throw new IllegalArgumentException("Invalid trigger item subtitle");
                }
                if (utf8Len(item.badge) > MAX_TRIGGER_ITEM_BADGE_BYTES) {
                    throw new IllegalArgumentException("Invalid trigger item badge");
                }
                if (!item.tint.isEmpty() && !isValidHexColorRGB(item.tint)) {
                    throw new IllegalArgumentException("Invalid trigger item tint");
                }
                if (utf8Len(item.keywords) > MAX_TRIGGER_ITEM_KEYWORDS_BYTES) {
                    throw new IllegalArgumentException("Invalid trigger item keywords");
                }
                if (utf8Len(item.insertText) > MAX_INSERT_TEXT_BYTES) {
                    throw new IllegalArgumentException("Invalid trigger item insertText");
                }
                if (!item.tokenLabel.isEmpty() && (item.tokenLabel.trim().isEmpty() || utf8Len(item.tokenLabel) > MAX_TOKEN_LABEL_BYTES)) {
                    throw new IllegalArgumentException("Invalid trigger item tokenLabel");
                }
                if (!item.event.isEmpty() && !isSafeToken(item.event)) {
                    throw new IllegalArgumentException("Invalid trigger item event");
                }
            }
        }
        return seenPrefixes;
    }

    private static void validateToolbarActions(List<ToolbarAction> actions, Set<String> declaredPrefixes) {
        if (actions.size() > MAX_TOOLBAR_ACTIONS) {
            throw new IllegalArgumentException("Too many blockeditor toolbarActions");
        }
        Set<String> seenIDs = new HashSet<>();
        for (ToolbarAction act : actions) {
            if (act == null || !isSafeToken(act.id) || !seenIDs.add(act.id)) {
                throw new IllegalArgumentException("Invalid or duplicate toolbarAction id");
            }
            if (act.label.trim().isEmpty() || utf8Len(act.label) > MAX_TOOLBAR_ACTION_LABEL_BYTES) {
                throw new IllegalArgumentException("Invalid toolbarAction label");
            }
            if (!act.icon.isEmpty() && (!isSafeToken(act.icon) || utf8Len(act.icon) > MAX_TOOLBAR_ACTION_ICON_BYTES)) {
                throw new IllegalArgumentException("Invalid toolbarAction icon");
            }
            if (!act.triggerPrefix.isEmpty() && !declaredPrefixes.contains(act.triggerPrefix)) {
                throw new IllegalArgumentException("toolbarAction references undeclared triggerPrefix");
            }
            if (utf8Len(act.insertText) > MAX_INSERT_TEXT_BYTES) {
                throw new IllegalArgumentException("Invalid toolbarAction insertText");
            }
            if (!act.event.isEmpty() && !isSafeToken(act.event)) {
                throw new IllegalArgumentException("Invalid toolbarAction event");
            }
        }
    }

    private static int utf8Len(String s) {
        return s == null ? 0 : s.getBytes(StandardCharsets.UTF_8).length;
    }

    static boolean isValidTriggerPrefix(String prefix) {
        if (prefix == null || prefix.length() < 1 || prefix.length() > 2) return false;
        for (int i = 0; i < prefix.length(); i++) {
            char c = prefix.charAt(i);
            if (c < 0x21 || c > 0x7e) return false;
        }
        return true;
    }

    static boolean isValidHexColorRGB(String hex) {
        if (hex == null || hex.length() != 7 || hex.charAt(0) != '#') return false;
        for (int i = 1; i < 7; i++) {
            char c = hex.charAt(i);
            boolean ok = (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F');
            if (!ok) return false;
        }
        return true;
    }

    static int parseHexColorRGB(String hex, int fallback) {
        if (!isValidHexColorRGB(hex)) return fallback;
        try {
            return 0xFF000000 | Integer.parseInt(hex.substring(1), 16);
        } catch (NumberFormatException ignored) {
            return fallback;
        }
    }

    private static boolean isWS(char c) {
        return c == ' ' || c == '\t' || c == '\n' || c == '\r';
    }

    private static boolean rangeOverlapsTokens(int start, int end, List<int[]> tokenBounds) {
        if (tokenBounds == null) return false;
        for (int[] b : tokenBounds) {
            if (b != null && b.length >= 2 && start < b[1] && end > b[0]) return true;
        }
        return false;
    }

    static TriggerMatch detectTrigger(List<Trigger> triggers, String text, int cursor, List<int[]> tokenBounds) {
        if (triggers == null || triggers.isEmpty() || text == null) return null;
        int cur = Math.max(0, Math.min(cursor, text.length()));
        int lineStart = cur;
        while (lineStart > 0) {
            char c = text.charAt(lineStart - 1);
            if (c == '\n' || c == '\r') break;
            lineStart--;
        }
        int wordStart = cur;
        while (wordStart > lineStart && !isWS(text.charAt(wordStart - 1))) {
            wordStart--;
        }
        TriggerMatch best = null;
        for (Trigger trig : triggers) {
            if (trig == null || trig.prefix.isEmpty()) continue;
            String prefix = trig.prefix;
            TriggerMatch candidate = null;
            if ("[[".equals(prefix)) {
                int idx = text.lastIndexOf("[[", cur - 1);
                if (idx >= lineStart && idx + 2 <= cur) {
                    String query = text.substring(idx + 2, cur);
                    boolean boundaryOk = idx == lineStart || isWS(text.charAt(idx - 1));
                    if (boundaryOk && !query.contains("]]") && !rangeOverlapsTokens(idx, cur, tokenBounds)) {
                        candidate = new TriggerMatch(trig, prefix, query, idx, cur);
                    }
                }
            } else {
                if (wordStart + prefix.length() <= cur && text.startsWith(prefix, wordStart)) {
                    if (!rangeOverlapsTokens(wordStart, cur, tokenBounds)) {
                        String query = text.substring(wordStart + prefix.length(), cur);
                        candidate = new TriggerMatch(trig, prefix, query, wordStart, cur);
                    }
                }
            }
            if (candidate != null) {
                if (best == null || candidate.start > best.start
                    || (candidate.start == best.start && candidate.prefix.length() > best.prefix.length())) {
                    best = candidate;
                }
            }
        }
        return best;
    }

    static List<TriggerItem> filterTriggerItems(Trigger trigger, String query) {
        if (trigger == null || trigger.items.isEmpty()) return Collections.emptyList();
        String q = query == null ? "" : query.trim().toLowerCase(Locale.ROOT);
        if (q.isEmpty()) return new ArrayList<>(trigger.items);
        List<TriggerItem> prefixMatches = new ArrayList<>();
        List<TriggerItem> otherMatches = new ArrayList<>();
        for (TriggerItem item : trigger.items) {
            String lbl = item.label.toLowerCase(Locale.ROOT);
            if (lbl.startsWith(q)) {
                prefixMatches.add(item);
                continue;
            }
            if (lbl.contains(q)
                || item.subtitle.toLowerCase(Locale.ROOT).contains(q)
                || item.badge.toLowerCase(Locale.ROOT).contains(q)
                || item.keywords.toLowerCase(Locale.ROOT).contains(q)) {
                otherMatches.add(item);
            }
        }
        prefixMatches.addAll(otherMatches);
        return prefixMatches;
    }

    /** A link the editor shows as its label. */
    static final class Token {
        final String label;
        final String text;
        final String tint;

        Token(String label, String text, String tint) {
            this.label = label == null ? "" : label;
            this.text = text == null ? "" : text;
            this.tint = tint == null ? "" : tint;
            if (this.label.trim().isEmpty() || this.text.trim().isEmpty()) {
                throw new IllegalArgumentException("Invalid blockeditor token");
            }
        }
    }

    /** A stored text as shown, with where each token is. */
    static final class ShownText {
        final StringBuilder text = new StringBuilder();
        final List<Token> tokens = new ArrayList<>();
        final List<Integer> starts = new ArrayList<>();

        ShownText(String stored, List<Token> known) {
            // Where each token is next, so no part of the text is searched twice.
            int[] next = new int[known.size()];
            for (int n = 0; n < next.length; n++) next[n] = stored.indexOf(known.get(n).text);
            int pos = 0;
            while (pos < stored.length()) {
                int at = -1;
                Token found = null;
                for (int n = 0; n < next.length; n++) {
                    Token token = known.get(n);
                    if (next[n] >= 0 && next[n] < pos) next[n] = stored.indexOf(token.text, pos);
                    int i = next[n];
                    if (i >= 0 && (at < 0 || i < at || (i == at && token.text.length() > found.text.length()))) {
                        at = i;
                        found = token;
                    }
                }
                if (found == null) break;
                text.append(stored, pos, at);
                tokens.add(found);
                starts.add(text.length());
                text.append(found.label);
                pos = at + found.text.length();
            }
            text.append(stored, pos, stored.length());
        }

        /** Where an offset in the stored text is on screen. Inside a link it is after its label. */
        int offset(int stored) {
            int shift = 0;
            for (int i = 0; i < tokens.size(); i++) {
                Token token = tokens.get(i);
                int start = starts.get(i) + shift;
                if (stored <= start) break;
                if (stored < start + token.text.length()) return starts.get(i) + token.label.length();
                shift += token.text.length() - token.label.length();
            }
            return stored - shift;
        }
    }

    static String serializeTokenizedText(String displayText, List<int[]> tokenBounds, List<String> tokenWireValues) {
        if (displayText == null) return "";
        if (tokenBounds == null || tokenWireValues == null || tokenBounds.isEmpty()) return displayText;
        int n = Math.min(tokenBounds.size(), tokenWireValues.size());
        Integer[] order = new Integer[n];
        for (int i = 0; i < n; i++) order[i] = i;
        Arrays.sort(order, (a, b) -> Integer.compare(tokenBounds.get(a)[0], tokenBounds.get(b)[0]));
        StringBuilder sb = new StringBuilder();
        int pos = 0;
        for (int idx : order) {
            int[] bounds = tokenBounds.get(idx);
            if (bounds == null || bounds.length < 2) continue;
            int s = Math.max(pos, Math.min(bounds[0], displayText.length()));
            int e = Math.max(s, Math.min(bounds[1], displayText.length()));
            if (s > pos) sb.append(displayText, pos, s);
            String wire = tokenWireValues.get(idx);
            if (wire != null) sb.append(wire);
            pos = e;
        }
        if (pos < displayText.length()) sb.append(displayText, pos, displayText.length());
        return sb.toString();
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

    private static final Pattern SAVE_REVISION = Pattern.compile("\"revision\":\"([A-Za-z0-9._:-]{1,128})\"");

    /** Returns the revision in a successful save response, or "". */
    static String parseSaveRevision(String raw) {
        if (!parseSaveOk(raw)) return "";
        Matcher match = SAVE_REVISION.matcher(raw);
        return match.find() ? match.group(1) : "";
    }

    /** Decides when changed text needs a new save timer. */
    static final class AutoSave {
        static final long DELAY_MILLIS = 1000L;
        private String title = null;
        private String markdown = null;
        private int failures = 0;

        /** Returns true when a timer must start for this unsaved text. */
        boolean changed(String title, String markdown, boolean newerWaiting) {
            if (!mayTry(newerWaiting)) return false;
            if (title.equals(this.title) && markdown.equals(this.markdown)) return false;
            this.title = title;
            this.markdown = markdown;
            return true;
        }

        void finished(boolean ok) {
            failures = ok ? 0 : failures + 1;
        }

        /** Someone pressed Save, so the wait between tries starts over. */
        void pressed() {
            failures = 0;
        }

        /** The first failure of a series is announced, not each new try. */
        boolean firstFailure() {
            return failures == 1;
        }

        /** How long to wait before the same text is tried again: 5 seconds, then twice as long each time, up to a minute. */
        long retryDelayMillis() {
            return failures == 0 ? DELAY_MILLIS : Math.min(5000L << (Math.min(failures, 5) - 1), 60000L);
        }

        /** Refused text waits for the person while newer text is there to see. */
        boolean mayTry(boolean newerWaiting) {
            return failures == 0 || !newerWaiting;
        }

        /** The app sent the document again, so text whose save failed is worth another try. */
        void retry() {
            if (failures > 0) reset();
        }

        void reset() {
            title = null;
            markdown = null;
        }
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
        private Memory memory = new Memory();
        /** The save whose result the editor has not seen yet. */
        private Flight flight = null;

        /** One save, and the text to save after it. Shared with the worker; lock it. */
        private static final class Flight {
            final String title;
            final String markdown;
            boolean done = false;
            boolean ok = false;
            String stored = "";
            Leaving next = null;

            Flight(String title, String markdown) {
                this.title = title;
                this.markdown = markdown;
            }
        }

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

        /** Saves from here on belong to the document of this memory. */
        void remember(Memory memory) {
            this.memory = memory;
        }

        boolean startSave(
            boolean readOnly,
            String saveSession,
            String revision,
            String titleSnapshot,
            String markdownSnapshot,
            SaveCallback callback
        ) {
            if (disposed || readOnly || saving || !isValidSaveSession(saveSession) || bridge == null) {
                return false;
            }
            saving = true;
            activeSession = saveSession;
            final Flight sent = new Flight(titleSnapshot, markdownSnapshot);
            flight = sent;
            final long expectedGen = generation;
            final Memory memory = this.memory;
            if (callback != null) {
                callback.onSavingChanged(true);
            }
            executor.accept(() -> {
                boolean ok;
                String stored = "";
                try {
                    String response = bridge.save(saveSession, revision, titleSnapshot, markdownSnapshot);
                    ok = parseSaveOk(response);
                    stored = parseSaveRevision(response);
                } catch (Exception ignored) {
                    ok = false;
                }
                if (ok) memory.saved(new Leaving(saveSession, revision, titleSnapshot, markdownSnapshot), stored);
                Leaving next;
                synchronized (sent) {
                    sent.done = true;
                    sent.ok = ok;
                    sent.stored = stored;
                    next = sent.next;
                }
                if (next != null) sendAfter(sent, next, memory);
                final boolean success = ok;
                final String storedRevision = stored;
                mainPoster.accept(() -> {
                    if (disposed || generation != expectedGen) {
                        return;
                    }
                    saving = false;
                    activeSession = "";
                    flight = null;
                    if (callback != null) {
                        callback.onSavingChanged(false);
                        callback.onFinished(success, titleSnapshot, markdownSnapshot, storedRevision);
                    }
                });
            });
            return true;
        }

        /**
         * Saves text whose editor is closing. A save in flight finishes first,
         * and this one then starts from the revision that save stored.
         */
        void leave(String saveSession, String revision, String title, String markdown) {
            if (disposed || !isValidSaveSession(saveSession) || bridge == null) return;
            generation++;
            saving = false;
            activeSession = "";
            Leaving text = new Leaving(saveSession, revision, title, markdown);
            final Memory memory = this.memory;
            memory.leave(text);
            Flight before = flight;
            flight = null;
            if (before != null) {
                synchronized (before) {
                    if (!before.done) {
                        before.next = text;
                        return;
                    }
                }
            }
            executor.accept(() -> sendAfter(before, text, memory));
        }

        private void sendAfter(Flight before, Leaving text, Memory memory) {
            String revision = text.revision;
            if (before != null && before.ok) {
                if (text.title.equals(before.title) && text.markdown.equals(before.markdown)) {
                    memory.settled(text);
                    return;
                }
                if (!before.stored.isEmpty()) revision = before.stored;
            }
            try {
                String response = bridge.leave(text.session, revision, text.title, text.markdown);
                if (parseSaveOk(response)) {
                    memory.saved(new Leaving(text.session, revision, text.title, text.markdown), parseSaveRevision(response));
                }
                if (response != null && !response.contains("\"unhandled\":true")) memory.settled(text);
            } catch (Exception ignored) {
            }
        }

        void cancelInFlightSave() {
            generation++;
            String sessionToCancel = activeSession;
            activeSession = "";
            saving = false;
            flight = null;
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
            int paraLines = 1;
            i++;
            while (i < lines.length) {
                String next = lines[i];
                String nt = next.trim();
                if (nt.isEmpty() || isBlockStarter(nt)) {
                    break;
                }
                para.append('\n').append(next);
                paraLines++;
                i++;
            }
            String paraText = para.toString();
            blocks.add(new Block(standaloneKind(paraText, paraLines), paraText, false, ""));
        }
        return blocks;
    }

    // ---- Pictures and tables ----

    /** The parts of a picture block, with the backslash escapes of Markdown removed. */
    static final class Picture {
        final String alt;
        final String address;
        final String title;

        Picture(String alt, String address, String title) {
            this.alt = alt == null ? "" : alt;
            this.address = address == null ? "" : address;
            this.title = title == null ? "" : title;
        }
    }

    /** Drops ASCII spaces and tabs from both ends, as every codec does here. */
    static String trimBlank(String s) {
        int start = 0;
        int end = s.length();
        while (start < end && (s.charAt(start) == ' ' || s.charAt(start) == '\t')) start++;
        while (end > start && (s.charAt(end - 1) == ' ' || s.charAt(end - 1) == '\t')) end--;
        return s.substring(start, end);
    }

    private static int skipBlank(String s, int i) {
        while (i < s.length() && (s.charAt(i) == ' ' || s.charAt(i) == '\t')) i++;
        return i;
    }

    private static boolean isAsciiPunct(char c) {
        return (c >= '!' && c <= '/') || (c >= ':' && c <= '@') || (c >= '[' && c <= '`') || (c >= '{' && c <= '~');
    }

    private static String unescapeMarkdown(String s) {
        if (s.indexOf('\\') < 0) return s;
        StringBuilder out = new StringBuilder(s.length());
        for (int i = 0; i < s.length(); i++) {
            if (s.charAt(i) == '\\' && i + 1 < s.length() && isAsciiPunct(s.charAt(i + 1))) i++;
            out.append(s.charAt(i));
        }
        return out.toString();
    }

    private static void writeEscaped(StringBuilder out, String s, String special) {
        for (int i = 0; i < s.length(); i++) {
            char c = s.charAt(i);
            if (c < 0x20 || c == 0x7f) c = ' ';
            if (special.indexOf(c) >= 0) out.append('\\');
            out.append(c);
        }
    }

    /** Reads the Markdown of a picture that stands alone, or returns null. */
    static Picture parsePicture(String text) {
        String t = trimBlank(text == null ? "" : text);
        if (!t.startsWith("![")) return null;
        int n = t.length();
        int i = 2;
        for (int depth = 0; i < n; i++) {
            char c = t.charAt(i);
            if (c == '\\') {
                i++;
            } else if (c == '[') {
                depth++;
            } else if (c == ']') {
                if (depth == 0) break;
                depth--;
            } else if (c < 0x20 && c != '\t') {
                return null;
            }
        }
        if (i + 1 >= n || t.charAt(i + 1) != '(') return null;
        String alt = t.substring(2, i);
        i = skipBlank(t, i + 2);
        String address;
        if (i < n && t.charAt(i) == '<') {
            int start = i + 1;
            for (i = start; i < n && t.charAt(i) != '>'; i++) {
                char c = t.charAt(i);
                if (c == '\\') i++;
                else if (c == '<' || c < 0x20) return null;
            }
            if (i >= n) return null;
            address = t.substring(start, i);
            i++;
        } else {
            int start = i;
            int depth = 0;
            for (; i < n; i++) {
                char c = t.charAt(i);
                if (c == '\\') {
                    i++;
                } else if (c == '(') {
                    depth++;
                } else if (c == ')') {
                    if (depth == 0) break;
                    depth--;
                } else if (c == ' ' || c == '\t') {
                    break;
                } else if (c < 0x20) {
                    return null;
                }
            }
            address = t.substring(start, Math.min(i, n));
            if (depth != 0) return null;
        }
        int afterAddress = i;
        i = skipBlank(t, i);
        String title = "";
        if (i < n && (t.charAt(i) == '"' || t.charAt(i) == '\'' || t.charAt(i) == '(')) {
            if (i == afterAddress) return null;
            char open = t.charAt(i);
            char end = open == '(' ? ')' : open;
            int start = i + 1;
            for (i = start; i < n && t.charAt(i) != end; i++) {
                char c = t.charAt(i);
                if (c == '\\') i++;
                else if ((open == '(' && c == '(') || (c < 0x20 && c != '\t')) return null;
            }
            if (i >= n) return null;
            title = t.substring(start, i);
            i = skipBlank(t, i + 1);
        }
        if (i != n - 1 || t.charAt(i) != ')') return null;
        Picture p = new Picture(unescapeMarkdown(alt), unescapeMarkdown(address), unescapeMarkdown(title));
        if (p.address.isEmpty() || utf8Len(p.address) > MAX_PICTURE_ADDRESS_BYTES
            || utf8Len(p.alt) > MAX_PICTURE_ALT_BYTES || utf8Len(p.title) > MAX_PICTURE_TITLE_BYTES) {
            return null;
        }
        return p;
    }

    /** Writes a picture in its clean form. */
    static String renderPicture(Picture p) {
        StringBuilder out = new StringBuilder("![");
        writeEscaped(out, p.alt, "\\[]");
        out.append("](");
        boolean angled = p.address.isEmpty();
        for (int i = 0; i < p.address.length() && !angled; i++) {
            angled = " \t()<>\r\n".indexOf(p.address.charAt(i)) >= 0;
        }
        if (angled) {
            out.append('<');
            writeEscaped(out, p.address, "\\<>");
            out.append('>');
        } else {
            writeEscaped(out, p.address, "\\");
        }
        if (!p.title.isEmpty()) {
            out.append(" \"");
            writeEscaped(out, p.title, "\\\"");
            out.append('"');
        }
        return out.append(')').toString();
    }

    /** The cells of a table block. Header, align and every row have the same length. */
    static final class Table {
        final List<String> header;
        /** "", "left", "center" or "right" per column. */
        final List<String> align;
        final List<List<String>> rows;

        Table(List<String> header, List<String> align, List<List<String>> rows) {
            this.header = header;
            this.align = align;
            this.rows = rows;
        }

        int columns() {
            return header.size();
        }

        /** The text of a cell. Row 0 is the header. */
        String cell(int row, int column) {
            return row == 0 ? header.get(column) : rows.get(row - 1).get(column);
        }

        void setCell(int row, int column, String text) {
            if (row == 0) header.set(column, text);
            else rows.get(row - 1).set(column, text);
        }

        boolean addRow(int at) {
            if (rows.size() + 1 >= MAX_TABLE_ROWS) return false;
            rows.add(Math.max(0, Math.min(at, rows.size())), new ArrayList<>(Collections.nCopies(columns(), "")));
            return true;
        }

        boolean deleteRow(int row) {
            if (row < 1 || row > rows.size()) return false;
            rows.remove(row - 1);
            return true;
        }

        boolean addColumn(int at) {
            if (columns() >= MAX_TABLE_COLUMNS) return false;
            int to = Math.max(0, Math.min(at, columns()));
            header.add(to, "");
            align.add(to, "");
            for (List<String> row : rows) row.add(to, "");
            return true;
        }

        boolean deleteColumn(int column) {
            if (columns() <= 1 || column < 0 || column >= columns()) return false;
            header.remove(column);
            align.remove(column);
            for (List<String> row : rows) row.remove(column);
            return true;
        }

        /** What a screen reader says for a cell: its place and the name of its column. */
        String cellLabel(int row, int column) {
            if (row == 0) return "Column " + (column + 1) + " header";
            String name = header.get(column);
            return "Row " + (row + 1) + ", column " + (column + 1) + (name.isEmpty() ? "" : ", " + name);
        }
    }

    /** Cuts a table row at its pipes. A backslash keeps the character after it. */
    private static boolean splitTableRow(String line, List<String> cells) {
        String t = trimBlank(line);
        boolean piped = false;
        if (t.startsWith("|")) {
            t = t.substring(1);
            piped = true;
        }
        int start = 0;
        for (int i = 0; i < t.length(); i++) {
            char c = t.charAt(i);
            if (c == '\\') {
                i++;
            } else if (c == '|') {
                cells.add(trimBlank(t.substring(start, i)).replace("\\|", "|"));
                start = i + 1;
                piped = true;
            }
        }
        String rest = t.substring(start);
        if (!trimBlank(rest).isEmpty() || cells.isEmpty()) cells.add(trimBlank(rest).replace("\\|", "|"));
        return piped;
    }

    private static final Pattern TABLE_MARK = Pattern.compile("^(:?)-+(:?)$");

    /** Reads the Markdown of a pipe table within the bounds, or returns null. */
    static Table parseTable(String text) {
        String[] lines = (text == null ? "" : text).split("\n", -1);
        if (lines.length < 2 || lines.length - 1 > MAX_TABLE_ROWS) return null;
        List<String> header = new ArrayList<>();
        List<String> marks = new ArrayList<>();
        boolean headPiped = splitTableRow(lines[0], header);
        boolean markPiped = splitTableRow(lines[1], marks);
        if (!headPiped || !markPiped || header.size() != marks.size()) return null;
        List<String> align = new ArrayList<>();
        for (String mark : marks) {
            Matcher m = TABLE_MARK.matcher(mark);
            if (!m.matches()) return null;
            boolean left = !m.group(1).isEmpty();
            boolean right = !m.group(2).isEmpty();
            align.add(left && right ? "center" : left ? "left" : right ? "right" : "");
        }
        List<List<String>> rows = new ArrayList<>();
        int width = header.size();
        for (int i = 2; i < lines.length; i++) {
            List<String> row = new ArrayList<>();
            splitTableRow(lines[i], row);
            rows.add(row);
            width = Math.max(width, row.size());
        }
        if (width > MAX_TABLE_COLUMNS) return null;
        while (header.size() < width) header.add("");
        while (align.size() < width) align.add("");
        for (String cell : header) if (utf8Len(cell) > MAX_TABLE_CELL_BYTES) return null;
        for (List<String> row : rows) {
            while (row.size() < width) row.add("");
            for (String cell : row) if (utf8Len(cell) > MAX_TABLE_CELL_BYTES) return null;
        }
        return new Table(header, align, rows);
    }

    private static void writeTableRow(StringBuilder out, List<String> cells, int width) {
        out.append('|');
        for (int i = 0; i < width; i++) {
            out.append(' ');
            if (i < cells.size()) {
                String cell = trimBlank(cells.get(i).replace("\r\n", " ").replace('\n', ' ').replace('\r', ' '));
                int slashes = 0;
                for (int k = 0; k < cell.length(); k++) {
                    char c = cell.charAt(k);
                    if (c == '|' && slashes % 2 == 0) out.append('\\');
                    slashes = c == '\\' ? slashes + 1 : 0;
                    out.append(c);
                }
            }
            out.append(" |");
        }
    }

    /** Writes a table in its clean form. */
    static String renderTable(Table table) {
        int width = table.header.size();
        for (List<String> row : table.rows) width = Math.max(width, row.size());
        if (width == 0) return "";
        StringBuilder out = new StringBuilder();
        writeTableRow(out, table.header, width);
        out.append("\n|");
        for (int i = 0; i < width; i++) {
            String a = i < table.align.size() ? table.align.get(i) : "";
            out.append(' ').append("left".equals(a) ? ":---" : "center".equals(a) ? ":---:" : "right".equals(a) ? "---:" : "---").append(" |");
        }
        for (List<String> row : table.rows) {
            out.append('\n');
            writeTableRow(out, row, width);
        }
        return out.toString();
    }

    /** The Markdown of the empty table a person inserts: three columns, a header and two rows. */
    static String newTable() {
        List<List<String>> rows = new ArrayList<>();
        for (int i = 0; i < 2; i++) rows.add(new ArrayList<>(Collections.nCopies(3, "")));
        return renderTable(new Table(new ArrayList<>(Collections.nCopies(3, "")), new ArrayList<>(Collections.nCopies(3, "")), rows));
    }

    /** A picture or a table keeps its Markdown as its text, so a block nobody edits is stored unchanged. */
    private static String standaloneKind(String text, int lines) {
        if (lines == 1) return parsePicture(text) != null ? "picture" : "paragraph";
        return parseTable(text) != null ? "table" : "paragraph";
    }

    /** Whether a block has a text field of its own. */
    static boolean takesText(String kind) {
        return !"divider".equals(kind) && !"picture".equals(kind) && !"table".equals(kind);
    }

    static boolean isValidPictureSession(String session) {
        return session != null && session.length() > 4 && (session.startsWith("blp-") || session.startsWith("blu-")) && isSafeToken(session);
    }

    /** How much smaller to decode a picture so that neither edge is over limit: 1, 2, 4 and so on. */
    static int sampleSize(int width, int height, int limit) {
        int sample = 1;
        while (limit > 0 && (width / sample > limit || height / sample > limit) && sample < 1024) sample *= 2;
        return sample;
    }

    /** The size of a picture shrunk to fit limit on its longer edge. It is never enlarged. */
    static int[] fitWithin(int width, int height, int limit) {
        int longer = Math.max(width, height);
        if (longer <= limit || longer <= 0) return new int[] {Math.max(1, width), Math.max(1, height)};
        return new int[] {
            Math.max(1, Math.round(width * (float) limit / longer)), Math.max(1, Math.round(height * (float) limit / longer))
        };
    }

    /** A plain file name ending in ".jpg" for a picked picture. */
    static String pictureName(String name) {
        String raw = name == null ? "" : name;
        int dot = raw.lastIndexOf('.');
        if (dot >= 0) raw = raw.substring(0, dot);
        StringBuilder stem = new StringBuilder();
        for (int i = 0; i < raw.length() && stem.length() < 80; i++) {
            char c = raw.charAt(i);
            stem.append(c < 0x20 || c == 0x7f || c == '/' || c == '\\' || c == ':' || Character.isSurrogate(c) ? ' ' : c);
        }
        String clean = stem.toString().trim();
        return (clean.isEmpty() || clean.startsWith(".") ? "picture" : clean) + ".jpg";
    }

    /**
     * Which pictures stay in memory. Those on screen always do. Of the others
     * the ones used longest ago go first once more than maxCount or maxBytes
     * are kept. Use it from one thread.
     */
    static final class PictureMemory<T> {
        private final int maxCount;
        private final long maxBytes;
        private final LinkedHashMap<String, T> kept = new LinkedHashMap<>(16, 0.75f, true);
        private final Map<String, Long> sizes = new LinkedHashMap<>();
        private long bytes;

        PictureMemory(int maxCount, long maxBytes) {
            this.maxCount = maxCount;
            this.maxBytes = maxBytes;
        }

        T get(String address) {
            return kept.get(address);
        }

        int size() {
            return kept.size();
        }

        long bytes() {
            return bytes;
        }

        /** Keeps a picture and returns the addresses dropped to make room. */
        List<String> put(String address, T picture, long size, Set<String> onScreen) {
            remove(address);
            kept.put(address, picture);
            sizes.put(address, size);
            bytes += size;
            return trim(onScreen);
        }

        List<String> trim(Set<String> onScreen) {
            List<String> dropped = new ArrayList<>();
            for (String address : new ArrayList<>(kept.keySet())) {
                if (kept.size() <= maxCount && bytes <= maxBytes) break;
                if (onScreen != null && onScreen.contains(address)) continue;
                remove(address);
                dropped.add(address);
            }
            return dropped;
        }

        void remove(String address) {
            if (kept.remove(address) != null) bytes -= sizes.remove(address);
        }

        void clear() {
            kept.clear();
            sizes.clear();
            bytes = 0;
        }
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
            String own = b.storedText();
            String rendered;
            switch (b.kind) {
                case "paragraph":
                    if (own.isEmpty()) continue;
                    rendered = own;
                    break;
                case "heading1":
                    rendered = own.isEmpty() ? "#" : "# " + own;
                    break;
                case "heading2":
                    rendered = own.isEmpty() ? "##" : "## " + own;
                    break;
                case "heading3":
                    rendered = own.isEmpty() ? "###" : "### " + own;
                    break;
                case "todo": {
                    String prefix = b.checked ? "- [x]" : "- [ ]";
                    rendered = own.isEmpty() ? prefix : prefix + " " + own;
                    break;
                }
                case "bullet":
                    rendered = own.isEmpty() ? "-" : "- " + own;
                    break;
                case "numbered":
                    rendered = own.isEmpty() ? numberCounter + "." : numberCounter + ". " + own;
                    break;
                case "quote":
                    rendered = prefixLines(own, "> ", ">");
                    break;
                case "callout":
                    rendered = own.isEmpty() ? "> [!NOTE]" : "> [!NOTE]\n" + prefixLines(own, "> ", ">");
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
                    if (own.isEmpty()) continue;
                    rendered = own;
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
