#!/usr/bin/perl
# U-Boot 1.1.4 environment image of the NSA310: 128 KiB = CRC32 (little endian) + "name=value\0…\0\0".
# Works on files only, never on a device; needs just perl-base (there is no Python on the NAS).
#   uboot-env.pl get IMAGE NAME            print a value (exit 1 when missing or the CRC is wrong)
#   uboot-env.pl set IMAGE OUT NAME VALUE  copy IMAGE to OUT with one existing variable changed
use strict; use warnings;
use constant SIZE => 0x20000;

my @table = map { my $c = $_; $c = $c & 1 ? 0xEDB88320 ^ ($c >> 1) : $c >> 1 for 1 .. 8; $c } 0 .. 255;
sub crc32 { my $c = 0xFFFFFFFF; $c = $table[($c ^ $_) & 255] ^ ($c >> 8) for unpack 'C*', $_[0]; return $c ^ 0xFFFFFFFF }

sub load {
  open my $f, '<:raw', $_[0] or die "$_[0]: $!\n";
  local $/; my $d = <$f>;
  length($d) == SIZE or die "$_[0]: not a 128 KiB environment image\n";
  unpack('V', $d) == crc32(substr $d, 4) or die "$_[0]: bad CRC\n";
  my $end = index $d, "\0\0", 4;
  $end > 4 or die "$_[0]: no end of environment\n";
  return ($d, split /\0/, substr($d, 4, $end - 4));
}

my ($cmd, $img, @a) = @ARGV;
if (($cmd // '') eq 'get' && @a == 1) {
  my (undef, @v) = load($img);
  for (@v) { if (index($_, "$a[0]=") == 0) { print substr($_, 1 + length $a[0]), "\n"; exit 0 } }
  exit 1;
} elsif (($cmd // '') eq 'set' && @a == 3) {
  my ($out, $name, $value) = @a;
  $value =~ /\A[\x20-\x7e]{1,250}\z/ or die "value must be 1-250 printable characters\n";
  my (undef, @v) = load($img);
  my $n = 0;
  for (@v) { if (index($_, "$name=") == 0) { $_ = "$name=$value"; $n++ } }
  $n == 1 or die "$name: expected exactly one definition, found $n\n";
  my $body = join("\0", @v) . "\0\0";
  length($body) <= SIZE - 4 or die "environment too large\n";
  $body .= "\0" x (SIZE - 4 - length $body);
  open my $f, '>:raw', $out or die "$out: $!\n";
  print $f pack('V', crc32($body)), $body; close $f or die "$out: $!\n";
} else { die "usage: uboot-env.pl get IMAGE NAME | set IMAGE OUT NAME VALUE\n" }
