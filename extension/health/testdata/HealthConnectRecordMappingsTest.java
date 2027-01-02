package dev.gofastr.nativeui;

import java.time.Duration;
import java.time.Instant;
import java.util.ArrayDeque;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collections;
import java.util.List;
import java.util.concurrent.Executor;
import java.util.function.Consumer;
import java.util.function.LongFunction;

public final class HealthConnectRecordMappingsTest {
    /* adapter methods */

    private static final class Context {
        static final String HEALTHCONNECT_SERVICE = "healthconnect";
        final HealthConnectManager manager;

        Context(HealthConnectManager manager) { this.manager = manager; }
        Object getSystemService(String name) { return manager; }
    }

    private interface OutcomeReceiver<T, E> {
        void onResult(T response);
        void onError(E error);
    }

    private static final class HealthConnectException extends RuntimeException {}

    private static HealthConnectPolicy.ProviderError mapException(HealthConnectException error) {
        return HealthConnectPolicy.ProviderError.FAILED;
    }

    private static final class TimeInstantRangeFilter {
        final Instant start;
        final Instant end;

        TimeInstantRangeFilter(Instant start, Instant end) {
            this.start = start;
            this.end = end;
        }

        static final class Builder {
            Instant start;
            Instant end;

            Builder setStartTime(Instant start) { this.start = start; return this; }
            Builder setEndTime(Instant end) { this.end = end; return this; }
            TimeInstantRangeFilter build() { return new TimeInstantRangeFilter(start, end); }
        }
    }

    private static final class ReadRecordsRequestUsingFilters<T> {
        final Class<T> type;
        final TimeInstantRangeFilter range;
        final int size;
        final long token;

        ReadRecordsRequestUsingFilters(Builder<T> builder) {
            type = builder.type;
            range = builder.range;
            size = builder.size;
            token = builder.token;
        }

        static final class Builder<T> {
            final Class<T> type;
            TimeInstantRangeFilter range;
            int size;
            long token = -1;

            Builder(Class<T> type) { this.type = type; }
            Builder<T> setTimeRangeFilter(TimeInstantRangeFilter range) { this.range = range; return this; }
            Builder<T> setPageSize(int size) { this.size = size; return this; }
            Builder<T> setPageToken(long token) { this.token = token; return this; }
            ReadRecordsRequestUsingFilters<T> build() { return new ReadRecordsRequestUsingFilters<>(this); }
        }
    }

    private static final class ReadRecordsResponse<T> {
        final List<T> records;
        final long nextToken;

        ReadRecordsResponse(List<T> records, long nextToken) {
            this.records = records;
            this.nextToken = nextToken;
        }

        List<T> getRecords() { return records; }
        long getNextPageToken() { return nextToken; }
    }

    private static final class HealthConnectManager {
        final HealthConnectPolicy.ReadQuery query;
        final LongFunction<ReadRecordsResponse<HeartRateRecord>> pages;
        final List<Long> tokens = new ArrayList<>();

        HealthConnectManager(HealthConnectPolicy.ReadQuery query,
                             LongFunction<ReadRecordsResponse<HeartRateRecord>> pages) {
            this.query = query;
            this.pages = pages;
        }

        @SuppressWarnings("unchecked")
        <T> void readRecords(ReadRecordsRequestUsingFilters<T> request, Executor executor,
                             OutcomeReceiver<ReadRecordsResponse<T>, HealthConnectException> callback) {
            check(request.type == HeartRateRecord.class, "expected a heart-rate request");
            check(request.range.start.equals(query.startTime) && request.range.end.equals(query.endTime),
                "each page must use the original time filter");
            check(request.size == query.maxRecords, "each page must use the requested page size");
            check(tokens.size() < 16, "read exceeded the 16-page budget");
            tokens.add(request.token);
            ReadRecordsResponse<T> page = (ReadRecordsResponse<T>) pages.apply(request.token);
            executor.execute(() -> callback.onResult(page));
        }
    }

    private static class IntervalRecord {
        Instant getStartTime() { throw new AssertionError("unexpected interval record"); }
        Instant getEndTime() { throw new AssertionError("unexpected interval record"); }
    }

    private static final class SleepSessionRecord extends IntervalRecord {}

    private static final class StepsRecord extends IntervalRecord {
        long getCount() { throw new AssertionError("unexpected steps record"); }
    }

    private static final class Metadata {}

    private static final class HeartRateRecord {
        final Instant start;
        final Instant end;
        final List<HeartRateSample> samples;

        HeartRateRecord(Instant start, Instant end, List<HeartRateSample> samples) {
            this.start = start;
            this.end = end;
            this.samples = samples;
        }

        List<HeartRateSample> getSamples() { return samples; }

        static final class Builder {
            final HeartRateRecord record;

            Builder(Metadata metadata, Instant start, Instant end, List<HeartRateSample> samples) {
                record = new HeartRateRecord(start, end, samples);
            }

            HeartRateRecord build() { return record; }
        }

        static final class HeartRateSample {
            final long bpm;
            final Instant time;

            HeartRateSample(long bpm, Instant time) {
                this.bpm = bpm;
                this.time = time;
            }

            long getBeatsPerMinute() { return bpm; }
            Instant getTime() { return time; }
        }
    }

    private static final class Mass {
        final double grams;

        Mass(double grams) { this.grams = grams; }
        static Mass fromGrams(double grams) { return new Mass(grams); }
        double getInGrams() { return grams; }
    }

    private static final class WeightRecord {
        final Instant time;
        final Mass mass;

        WeightRecord(Instant time, Mass mass) {
            this.time = time;
            this.mass = mass;
        }

        Instant getTime() { return time; }
        Mass getWeight() { return mass; }

        static final class Builder {
            final WeightRecord record;

            Builder(Metadata metadata, Instant time, Mass mass) {
                record = new WeightRecord(time, mass);
            }

            WeightRecord build() { return record; }
        }
    }

    private static String recordId(Object record) { return "interval"; }

    private static void check(boolean ok, String message) {
        if (!ok) throw new AssertionError(message);
    }

    public static void main(String[] args) {
        if (args.length > 0) {
            for (String scenario : args) {
                if ("default".equals(scenario)) {
                    runDefault();
                } else {
                    readAcrossPages(scenario);
                }
            }
            return;
        }
        runDefault();
    }

    private static void runDefault() {
        Instant start = Instant.parse("2026-04-01T08:00:00Z");
        Instant end = start.plusSeconds(3600);
        HealthConnectPolicy.ReadQuery query = HealthConnectPolicy.validateRead("heart-rate", start.toString(), end.toString(), 2);
        HeartRateRecord straddling = new HeartRateRecord(start, end.plusSeconds(60), Arrays.asList(
            new HeartRateRecord.HeartRateSample(72, start),
            new HeartRateRecord.HeartRateSample(74, end),
            new HeartRateRecord.HeartRateSample(75, end.plusSeconds(1))));
        HeartRateRecord inside = new HeartRateRecord(start.plusSeconds(120), end, Collections.singletonList(
            new HeartRateRecord.HeartRateSample(73, end.minusNanos(1))));
        List<HealthConnectPolicy.Record> out = new ArrayList<>();
        appendHeartRateSamples(straddling, query, out);
        appendHeartRateSamples(inside, query, out);
        check(out.size() == 2 && out.get(0).startTime.equals(start)
            && out.get(1).startTime.equals(end.minusNanos(1)) && out.get(1).value == 73,
            "samples in the straddling interval must be checked before the limit fills");

        Metadata metadata = new Metadata();
        HeartRateRecord heartRate = heartRateRecord(metadata, HealthConnectPolicy.validateWrite(
            "heart-rate", start.toString(), end.toString(), 73, "bpm"));
        check(heartRate.start.equals(start) && heartRate.end.equals(end) && heartRate.samples.size() == 1
            && heartRate.samples.get(0).time.equals(start) && heartRate.samples.get(0).bpm == 73,
            "heart-rate write must pass the interval and whole BPM to the builder");
        WeightRecord weight = weightRecord(metadata, HealthConnectPolicy.validateWrite(
            "weight", start.toString(), start.toString(), 72.5, "kg"));
        check(weight.time.equals(start) && weight.mass.grams == 72500,
            "weight write must pass the instant and convert kilograms to grams");
    }

    private static void readAcrossPages(String scenario) {
        Instant start = Instant.parse("2026-04-01T08:00:00Z");
        Instant end = start.plusSeconds(3600);
        int limit = scenario.equals("page-limit") ? 2 : 1;
        HealthConnectPolicy.ReadQuery query = HealthConnectPolicy.validateRead(
            "heart-rate", start.toString(), end.toString(), limit);
        HeartRateRecord excluded = new HeartRateRecord(start, end, Collections.singletonList(
            new HeartRateRecord.HeartRateSample(72, end)));
        HeartRateRecord inside = new HeartRateRecord(start.plusSeconds(120), end, Arrays.asList(
            new HeartRateRecord.HeartRateSample(73, end.minusSeconds(2)),
            new HeartRateRecord.HeartRateSample(74, end.minusSeconds(1))));
        HeartRateRecord oneSample = new HeartRateRecord(start, end, Collections.singletonList(
            inside.samples.get(0)));
        HealthConnectManager manager = new HealthConnectManager(query, token -> {
            switch (scenario) {
                case "later-page":
                    return token == -1
                        ? new ReadRecordsResponse<>(Collections.singletonList(excluded), 0)
                        : new ReadRecordsResponse<>(Collections.singletonList(inside), 42);
                case "end-of-results":
                    return new ReadRecordsResponse<>(Collections.emptyList(), token == -1 ? 0 : -1);
                case "page-limit":
                    return new ReadRecordsResponse<>(token == -1 ? Collections.singletonList(oneSample)
                        : Collections.emptyList(), token + 1);
                case "continuation-error":
                    if (token != -1) throw new SecurityException("permission revoked");
                    return new ReadRecordsResponse<>(Collections.emptyList(), 0);
                default:
                    throw new AssertionError("unknown read scenario " + scenario);
            }
        });
        ArrayDeque<Runnable> callbacks = new ArrayDeque<>();
        List<List<HealthConnectPolicy.Record>> results = new ArrayList<>();
        List<HealthConnectPolicy.ProviderError> errors = new ArrayList<>();
        readRecords(new Context(manager), callbacks::addLast, query, results::add, errors::add);
        while (!callbacks.isEmpty()) {
            callbacks.removeFirst().run();
        }

        if (scenario.equals("continuation-error")) {
            check(results.isEmpty() && errors.equals(Collections.singletonList(HealthConnectPolicy.ProviderError.SECURITY)),
                "a continuation failure must settle once with the provider error");
        } else {
            check(results.size() == 1 && errors.isEmpty(), "read must complete exactly once");
            List<HealthConnectPolicy.Record> records = results.get(0);
            if (scenario.equals("end-of-results")) {
                check(records.isEmpty(), "an exhausted read with no matching samples must return an empty result");
            } else {
                check(records.size() == 1 && records.get(0).startTime.equals(end.minusSeconds(2))
                    && records.get(0).value == 73,
                    "expected one in-range 73 BPM sample, got " + records.size() + " samples");
            }
        }
        if (scenario.equals("page-limit")) {
            check(manager.tokens.size() == 16, "read must return the samples collected at the 16-page budget");
            for (int i = 0; i < manager.tokens.size(); i++) {
                check(manager.tokens.get(i) == i - 1, "read must use each returned page token");
            }
        } else {
            check(manager.tokens.equals(Arrays.asList(-1L, 0L)), "read must request only the first and second pages");
        }
    }
}
