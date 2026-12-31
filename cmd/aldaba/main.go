// Command aldaba is the operator's tool. Run it from the folder of a product's program: it reads the
// product's name from the program itself. Add it once with
// go get -tool github.com/MauricioLeon54/aldaba/cmd/aldaba, then run go tool aldaba:
//
//	aldaba new acme -name "Acme Box" -logo logo.svg  start a product: its program, ready to build
//	aldaba release 0.2.0 -notes "Faster printing"   build, sign and publish a version
//	aldaba prepare dev 0.2.0                        turn a new box into this product's box, over a cable
//	aldaba image dev 0.2.0 -chip airoha             the same, as a firmware image for many boxes
//	aldaba label 94:83:c4:00:00:01 -o label.svg     the label to stick on it
//
// It uses the aws, ssh and docker commands you already have, with their own configuration.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"
)

const usage = `aldaba <command>, from the folder of your box program

  new ID [-name TEXT] [-logo SVG] [-color HEX] [-stages LIST] [-o DIR]  start a product, from any folder
  release VERSION [-notes TEXT]              build, sign and publish a version
  prepare STAGE VERSION [-bench] [-host IP]  install it on a new box, over a cable
  image STAGE VERSION -chip CHIP [-o DIR]    make a firmware image with it
  label SERIAL [-o FILE]                     make the label of a box; -logo and -color override the program's
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, tool{output: os.Stdout, execute: executeCommand, closePause: closePause}, os.Args[1:]); err != nil {
		if errors.Is(err, errUsage) {
			fmt.Fprint(os.Stderr, usage)
			os.Exit(2)
		}
		fmt.Fprintln(os.Stderr, "aldaba:", err)
		os.Exit(1)
	}
}

var errUsage = errors.New("usage")

// tool is one run. Tests replace execute and closePause.
type tool struct {
	output     io.Writer
	execute    func(ctx context.Context, call call) ([]byte, error)
	closePause time.Duration
}

func (tool tool) say(format string, arguments ...any) {
	fmt.Fprintf(tool.output, format+"\n", arguments...)
}

func run(ctx context.Context, tool tool, arguments []string) error {
	if len(arguments) == 0 {
		return errUsage
	}
	flags := flag.NewFlagSet(arguments[0], flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	switch arguments[0] {
	case "new":
		created := newProduct{}
		flags.StringVar(&created.name, "name", "", "")
		flags.StringVar(&created.stages, "stages", "dev,prod", "")
		flags.StringVar(&created.logoPath, "logo", "", "")
		flags.StringVar(&created.color, "color", "", "")
		flags.StringVar(&created.directory, "o", "", "")
		values, err := parse(flags, arguments[1:], 1)
		if err != nil {
			return err
		}
		created.id = values[0]
		return tool.create(ctx, created)
	case "release":
		notes := flags.String("notes", "", "")
		values, err := parse(flags, arguments[1:], 1)
		if err != nil {
			return err
		}
		return tool.release(ctx, values[0], *notes)
	case "prepare":
		isBench := flags.Bool("bench", false, "")
		host := flags.String("host", "192.168.8.1", "")
		values, err := parse(flags, arguments[1:], 2)
		if err != nil {
			return err
		}
		return tool.prepare(ctx, values[0], values[1], *host, *isBench)
	case "image":
		chip := flags.String("chip", "", "")
		directory := flags.String("o", ".", "")
		values, err := parse(flags, arguments[1:], 2)
		if err != nil {
			return err
		}
		return tool.image(ctx, values[0], values[1], *chip, *directory)
	case "label":
		logo := flags.String("logo", "", "")
		color := flags.String("color", "", "")
		path := flags.String("o", "label.svg", "")
		values, err := parse(flags, arguments[1:], 1)
		if err != nil {
			return err
		}
		return tool.label(ctx, values[0], *logo, *color, *path)
	}
	return errUsage
}

// parse takes flags before, between or after the values.
func parse(flags *flag.FlagSet, arguments []string, wanted int) ([]string, error) {
	var values []string
	for {
		if err := flags.Parse(arguments); err != nil {
			return nil, errUsage
		}
		if flags.NArg() == 0 {
			break
		}
		values, arguments = append(values, flags.Arg(0)), flags.Args()[1:]
	}
	if len(values) != wanted {
		return nil, errUsage
	}
	return values, nil
}
