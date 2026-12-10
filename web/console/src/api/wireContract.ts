// UI models may require optional wire fields or narrow values validated by the server.
// A field added to either shape still needs an explicit decision, including inside lists.
export type WireContract<Domain, Wire> = FieldsMatch<NonNullable<Domain>, NonNullable<Wire>>;

type FieldsMatch<Domain, Wire> = [Domain] extends [readonly (infer Item)[]]
  ? [Wire] extends [readonly (infer WireItem)[]]
    ? FieldsMatch<NonNullable<Item>, NonNullable<WireItem>>
    : false
  : [Domain] extends [object]
    ? Exclude<keyof Domain, keyof Wire> | Exclude<keyof Wire, keyof Domain> extends never
      ? false extends {
          [Key in keyof Domain & keyof Wire]-?: FieldsMatch<
            NonNullable<Domain[Key]>,
            NonNullable<Wire[Key]>
          >;
        }[keyof Domain & keyof Wire]
        ? false
        : true
      : false
    : [Domain] extends [Wire]
      ? true
      : false;

export type AssertWire<Match extends true> = Match;

export type WireKeys<Wire, Keys extends keyof Wire = never> =
  Exclude<keyof Wire, Keys> extends never ? true : false;
