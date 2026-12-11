package dev.gofastr.nativeui;

import java.time.Instant;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collections;
import java.util.List;

public final class HealthConnectRecordMappingsTest {
    /* record conversion methods */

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
    }

    private static final class WeightRecord {
        final Instant time;
        final Mass mass;

        WeightRecord(Instant time, Mass mass) {
            this.time = time;
            this.mass = mass;
        }

        static final class Builder {
            final WeightRecord record;

            Builder(Metadata metadata, Instant time, Mass mass) {
                record = new WeightRecord(time, mass);
            }

            WeightRecord build() { return record; }
        }
    }

    private static String recordId(HeartRateRecord record) { return "interval"; }

    private static void check(boolean ok, String message) {
        if (!ok) throw new AssertionError(message);
    }

    public static void main(String[] args) {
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
}
